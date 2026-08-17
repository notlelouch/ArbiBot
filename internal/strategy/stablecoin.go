// internal/strategy/stablecoin.go
package strategy

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// StablecoinConfig defines arbitrage parameters for stablecoin-specific strategies
type StablecoinConfig struct {
	EntryThreshold        float64 // % deviation from peg required to enter (e.g., 0.3% for USDC)
	ExitThreshold         float64 // % deviation to exit (tighter than entry, e.g., 0.05%)
	MaxPositions          int     // max concurrent stablecoin arb positions
	NotionalPerSideUSDT   float64 // USDT notional per leg for stablecoin pairs (typically large because spreads are tight)
	MaxAdds               int     // max averages-in before pausing
	Symbols               []string // stablecoin symbols to monitor (e.g., ["USDC", "USDT", "BUSD"])
}

// StablecoinPosition tracks a peg-arbitrage position
type StablecoinPosition struct {
	Symbol            string
	LongExchange      string
	ShortExchange     string
	EntryLongPx       float64   // entry price on long exchange
	EntryShortPx      float64   // entry price on short exchange
	Qty               float64   // units
	Notional          float64   // total notional
	EntryDeviation    float64   // peg deviation % at entry (positive if long exchange underpriced)
	EntryTime         time.Time
	AddCount          int
	LastAddDeviation  float64
}

// StablecoinEngine manages stablecoin peg-arbitrage positions
type StablecoinEngine struct {
	mu                sync.Mutex
	positions         map[string]*StablecoinPosition
	config            StablecoinConfig
	trader            Trader
	totalRealizedPnL  float64
	closedTradeCount  int
	lastStatusLogTime time.Time
}

// NewStablecoinEngine creates a stablecoin-specific arbitrage engine
func NewStablecoinEngine(config StablecoinConfig, trader Trader) *StablecoinEngine {
	return &StablecoinEngine{
		positions:         make(map[string]*StablecoinPosition),
		config:            config,
		trader:            trader,
		lastStatusLogTime: time.Now(),
	}
}

// EvaluatePegDeviation calculates the peg deviation % between two prices
// Positive = long exchange underpriced (long there, short elsewhere)
// Negative = long exchange overpriced (don't trade)
func (se *StablecoinEngine) EvaluatePegDeviation(longPx, shortPx float64) float64 {
	if longPx <= 0 || shortPx <= 0 {
		return 0
	}
	// deviation = (longPx - shortPx) / shortPx
	// positive = long is cheap relative to short
	return (longPx - shortPx) / shortPx
}

// ShouldOpenStablecoinPosition determines if a peg deviation is large enough to enter
func (se *StablecoinEngine) ShouldOpenStablecoinPosition(deviation float64) bool {
	return deviation >= se.config.EntryThreshold
}

// ShouldCloseStablecoinPosition determines if peg has converged enough to exit
func (se *StablecoinEngine) ShouldCloseStablecoinPosition(deviation float64) bool {
	// Close when deviation shrinks below exit threshold
	return deviation <= se.config.ExitThreshold
}

// OpenPosition opens a new stablecoin peg-arbitrage position
// Returns (position object, error)
func (se *StablecoinEngine) OpenPosition(symbol string, longExchange, shortExchange string, longPx, shortPx float64) (*StablecoinPosition, error) {
	se.mu.Lock()
	defer se.mu.Unlock()

	if se.trader == nil {
		log.Printf("[DRY-RUN] Stablecoin %s: would open LONG on %s @ %.6f / SHORT on %s @ %.6f (deviation=%.4f%%)",
			symbol, longExchange, longPx, shortExchange, shortPx, se.EvaluatePegDeviation(longPx, shortPx)*100)
		return nil, fmt.Errorf("dry-run mode: no real orders placed")
	}

	// Check max positions constraint
	if len(se.positions) >= se.config.MaxPositions {
		return nil, fmt.Errorf("max stablecoin positions (%d) reached", se.config.MaxPositions)
	}

	// Normalize quantities for the specific symbol
	qty, err := se.trader.NormalizeQty(longExchange, symbol, se.config.NotionalPerSideUSDT/longPx)
	if err != nil {
		return nil, fmt.Errorf("failed to normalize qty for %s on %s: %w", symbol, longExchange, err)
	}

	// Set leverage if needed
	if err := se.trader.SetLeverage(longExchange, symbol); err != nil {
		log.Printf("[WARNING] Failed to set leverage for %s on %s: %v", symbol, longExchange, err)
	}
	if err := se.trader.SetLeverage(shortExchange, symbol); err != nil {
		log.Printf("[WARNING] Failed to set leverage for %s on %s: %v", symbol, shortExchange, err)
	}

	// Place long order (underpriced exchange)
	longFilled, longOrderID, err := se.trader.OpenLong(longExchange, symbol, qty, longPx)
	if err != nil || longFilled == 0 {
		log.Printf("[ERROR] Failed to open LONG %s on %s: %v (filled=%.4f)", symbol, longExchange, err, longFilled)
		return nil, fmt.Errorf("long leg failed: %w", err)
	}

	// Place short order (overpriced exchange)
	shortFilled, shortOrderID, err := se.trader.OpenShort(shortExchange, symbol, qty, shortPx)
	if err != nil {
		log.Printf("[ERROR] Short order failed, unwinding long: %v", err)
		// Unwind long if short fails
		_, _, unwErr := se.trader.CloseLong(longExchange, symbol, longFilled, longPx)
		if unwErr != nil {
			log.Printf("[ERROR] Failed to unwind long leg: %v", unwErr)
		}
		return nil, fmt.Errorf("short leg failed, long unwound: %w", err)
	}

	// Handle fill mismatch: trim long to match short
	actualQty := longFilled
	if shortFilled < longFilled {
		excess := longFilled - shortFilled
		_, _, trimErr := se.trader.CloseLong(longExchange, symbol, excess, longPx)
		if trimErr != nil {
			log.Printf("[WARNING] Failed to trim excess long: %v", trimErr)
		}
		actualQty = shortFilled
	} else if shortFilled > longFilled {
		excess := shortFilled - longFilled
		_, _, trimErr := se.trader.CloseShort(shortExchange, symbol, excess, shortPx)
		if trimErr != nil {
			log.Printf("[WARNING] Failed to trim excess short: %v", trimErr)
		}
		actualQty = longFilled
	}

	deviation := se.EvaluatePegDeviation(longPx, shortPx)
	notional := actualQty * longPx

	pos := &StablecoinPosition{
		Symbol:        symbol,
		LongExchange:  longExchange,
		ShortExchange: shortExchange,
		EntryLongPx:   longPx,
		EntryShortPx:  shortPx,
		Qty:           actualQty,
		Notional:      notional,
		EntryDeviation: deviation,
		EntryTime:     time.Now(),
		AddCount:      0,
		LastAddDeviation: deviation,
	}

	se.positions[symbol] = pos
	log.Printf("[STABLECOIN] Opened %s: LONG %.4f @ %.6f on %s / SHORT %.4f @ %.6f on %s (deviation=%.4f%%) [%s / %s]",
		symbol, actualQty, longPx, longExchange, actualQty, shortPx, shortExchange,
		deviation*100, longOrderID, shortOrderID)

	return pos, nil
}

// ClosePosition closes an existing stablecoin position
func (se *StablecoinEngine) ClosePosition(symbol string, currentLongPx, currentShortPx float64) error {
	se.mu.Lock()
	pos, exists := se.positions[symbol]
	se.mu.Unlock()

	if !exists {
		return fmt.Errorf("no position for %s", symbol)
	}

	if se.trader == nil {
		log.Printf("[DRY-RUN] Would close stablecoin %s: LONG on %s / SHORT on %s (at %.6f / %.6f)",
			symbol, pos.LongExchange, pos.ShortExchange, currentLongPx, currentShortPx)
		se.mu.Lock()
		delete(se.positions, symbol)
		se.mu.Unlock()
		return nil
	}

	// Close long leg
	longClosed, _, longErr := se.trader.CloseLong(pos.LongExchange, symbol, pos.Qty, currentLongPx)
	if longErr != nil || longClosed == 0 {
		return fmt.Errorf("failed to close long: %w", longErr)
	}

	// Close short leg
	shortClosed, _, shortErr := se.trader.CloseShort(pos.ShortExchange, symbol, pos.Qty, currentShortPx)
	if shortErr != nil || shortClosed == 0 {
		// If short close fails, restore long
		_, _, restErr := se.trader.OpenLong(pos.LongExchange, symbol, longClosed, currentLongPx)
		if restErr != nil {
			log.Printf("[ERROR] Failed to restore long after short close failure: %v", restErr)
		}
		return fmt.Errorf("failed to close short: %w", shortErr)
	}

	// Calculate realized PnL on actual quantities closed
	closedQty := longClosed
	if shortClosed < longClosed {
		closedQty = shortClosed
	}

	// Peg arbitrage PnL = (short entry price - long entry price) * qty
	// (We're short at a higher price, long at a lower price)
	realizedPnL := (pos.EntryShortPx - pos.EntryLongPx) * closedQty

	se.mu.Lock()
	se.totalRealizedPnL += realizedPnL
	se.closedTradeCount++
	delete(se.positions, symbol)
	se.mu.Unlock()

	log.Printf("[STABLECOIN] Closed %s: closed %.4f units with PnL=%.4f USDT (cumulative PnL=%.2f, trades=%d)",
		symbol, closedQty, realizedPnL, se.totalRealizedPnL, se.closedTradeCount)

	return nil
}

// GetPositions returns a snapshot of all open stablecoin positions
func (se *StablecoinEngine) GetPositions() map[string]*StablecoinPosition {
	se.mu.Lock()
	defer se.mu.Unlock()

	result := make(map[string]*StablecoinPosition)
	for k, v := range se.positions {
		result[k] = v
	}
	return result
}

// GetTotalRealizedPnL returns cumulative PnL from closed positions
func (se *StablecoinEngine) GetTotalRealizedPnL() float64 {
	se.mu.Lock()
	defer se.mu.Unlock()
	return se.totalRealizedPnL
}

// GetClosedTradeCount returns the number of closed stablecoin positions
func (se *StablecoinEngine) GetClosedTradeCount() int {
	se.mu.Lock()
	defer se.mu.Unlock()
	return se.closedTradeCount
}

// IsStablecoin returns true if the symbol is in the monitored stablecoin list
func (se *StablecoinEngine) IsStablecoin(symbol string) bool {
	for _, sc := range se.config.Symbols {
		if sc == symbol {
			return true
		}
	}
	return false
}
