// internal/strategy/meme_volatility.go
package strategy

import (
	"fmt"
	"log"
	"math"
	"sync"
	"time"
)

// MemeVolatilityConfig defines parameters for meme coin volatility trading
type MemeVolatilityConfig struct {
	EntryThreshold        float64   // % divergence to open (e.g., 1.0% for meme coins)
	ExitThreshold         float64   // % convergence to close (e.g., 0.1%)
	MaxPositions          int       // max concurrent meme positions
	NotionalPerSideUSDT   float64   // USDT notional per leg
	MaxAdds               int       // max averages-in before pausing
	MaxVolatilityHoldTime time.Duration // max time to hold before force-closing
	StopLossPercent       float64   // stop-loss % (0 = no stop-loss)
	Symbols               []string  // meme coin symbols to monitor
}

// VolatilitySnapshot tracks price volatility for a symbol
type VolatilitySnapshot struct {
	Symbol              string
	Exchange            string
	CurrentPrice        float64
	HighPrice           float64   // highest price in lookback window
	LowPrice            float64   // lowest price in lookback window
	Volatility          float64   // standard deviation
	RecentDivergence    float64   // largest recent divergence %
	PriceHistory        []float64 // for volatility calculation
	LastUpdate          time.Time
}

// MemePosition tracks a volatility-based position on meme coins
type MemePosition struct {
	Symbol            string
	LongExchange      string
	ShortExchange     string
	EntryLongPx       float64
	EntryShortPx      float64
	Qty               float64
	Notional          float64
	EntrySpread       float64   // divergence % at entry
	EntryTime         time.Time
	AddCount          int
	LastAddSpread     float64
	HighestProfitSpread float64 // track best PnL point
	LowestProfitSpread float64  // track worst PnL point
}

// MemeVolatilityEngine manages meme coin volatility arbitrage positions
type MemeVolatilityEngine struct {
	mu                sync.Mutex
	positions         map[string]*MemePosition
	volatilityData    map[string]*VolatilitySnapshot // [symbol] => volatility info
	config            MemeVolatilityConfig
	trader            Trader
	totalRealizedPnL  float64
	closedTradeCount  int
	lastStatusLogTime time.Time
}

// NewMemeVolatilityEngine creates a meme coin volatility arbitrage engine
func NewMemeVolatilityEngine(config MemeVolatilityConfig, trader Trader) *MemeVolatilityEngine {
	return &MemeVolatilityEngine{
		positions:         make(map[string]*MemePosition),
		volatilityData:    make(map[string]*VolatilitySnapshot),
		config:            config,
		trader:            trader,
		lastStatusLogTime: time.Now(),
	}
}

// UpdatePriceHistory adds a new price point and recalculates volatility
func (me *MemeVolatilityEngine) UpdatePriceHistory(symbol, exchange string, price float64) {
	me.mu.Lock()
	defer me.mu.Unlock()

	key := symbol
	if _, exists := me.volatilityData[key]; !exists {
		me.volatilityData[key] = &VolatilitySnapshot{
			Symbol:       symbol,
			Exchange:     exchange,
			PriceHistory: []float64{},
		}
	}

	vs := me.volatilityData[key]
	vs.CurrentPrice = price
	vs.LastUpdate = time.Now()

	// Keep last 100 prices for volatility calculation
	vs.PriceHistory = append(vs.PriceHistory, price)
	if len(vs.PriceHistory) > 100 {
		vs.PriceHistory = vs.PriceHistory[1:]
	}

	// Update high/low
	if vs.HighPrice == 0 || price > vs.HighPrice {
		vs.HighPrice = price
	}
	if vs.LowPrice == 0 || price < vs.LowPrice {
		vs.LowPrice = price
	}

	// Recalculate volatility (standard deviation)
	if len(vs.PriceHistory) >= 2 {
		mean := 0.0
		for _, p := range vs.PriceHistory {
			mean += p
		}
		mean /= float64(len(vs.PriceHistory))

		variance := 0.0
		for _, p := range vs.PriceHistory {
			diff := p - mean
			variance += diff * diff
		}
		variance /= float64(len(vs.PriceHistory))
		vs.Volatility = math.Sqrt(variance) / mean // normalized volatility
	}
}

// RecordDivergence updates the largest recent divergence between exchanges
func (me *MemeVolatilityEngine) RecordDivergence(symbol string, divergence float64) {
	me.mu.Lock()
	defer me.mu.Unlock()

	key := symbol
	if _, exists := me.volatilityData[key]; !exists {
		me.volatilityData[key] = &VolatilitySnapshot{
			Symbol: symbol,
		}
	}

	vs := me.volatilityData[key]
	if math.Abs(divergence) > math.Abs(vs.RecentDivergence) {
		vs.RecentDivergence = divergence
	}
}

// IsHighVolatility checks if a symbol's volatility exceeds the entry threshold
func (me *MemeVolatilityEngine) IsHighVolatility(symbol string) (volatility float64, isHigh bool) {
	me.mu.Lock()
	defer me.mu.Unlock()

	if vs, exists := me.volatilityData[symbol]; exists {
		// Consider high if volatility > 2% or recent divergence > entry threshold
		return vs.Volatility, vs.Volatility > 0.02 || math.Abs(vs.RecentDivergence) > me.config.EntryThreshold
	}

	return 0, false
}

// ShouldOpenMemePosition checks if conditions are right to open a position
func (me *MemeVolatilityEngine) ShouldOpenMemePosition(divergence float64, volatility float64) bool {
	// Open if divergence exceeds entry threshold AND volatility is elevated
	return math.Abs(divergence) >= me.config.EntryThreshold && volatility > 0.01
}

// ShouldCloseMemePosition checks exit conditions (convergence, time-based, or stop-loss)
func (me *MemeVolatilityEngine) ShouldCloseMemePosition(symbol string, currentSpread float64, pos *MemePosition) (reason string) {
	// Exit 1: Spread converged
	if math.Abs(currentSpread) <= me.config.ExitThreshold {
		return "converged"
	}

	// Exit 2: Stop-loss triggered
	if me.config.StopLossPercent > 0 {
		maxLoss := me.config.StopLossPercent
		loss := math.Abs(currentSpread - pos.EntrySpread)
		if loss >= maxLoss {
			return "stop-loss"
		}
	}

	// Exit 3: Max hold time exceeded
	if me.config.MaxVolatilityHoldTime > 0 {
		if time.Since(pos.EntryTime) > me.config.MaxVolatilityHoldTime {
			return "timeout"
		}
	}

	return "" // no exit condition met
}

// OpenPosition opens a new meme coin volatility position
func (me *MemeVolatilityEngine) OpenPosition(symbol string, longExchange, shortExchange string, longPx, shortPx float64, volatility float64) (*MemePosition, error) {
	me.mu.Lock()
	defer me.mu.Unlock()

	if me.trader == nil {
		divergence := (shortPx - longPx) / longPx * 100
		log.Printf("[DRY-RUN] Meme %s: would open LONG on %s @ %.6f / SHORT on %s @ %.6f (spread=%.2f%%, vol=%.2f%%)",
			symbol, longExchange, longPx, shortExchange, shortPx, divergence, volatility*100)
		return nil, fmt.Errorf("dry-run mode: no real orders placed")
	}

	// Check max positions constraint
	if len(me.positions) >= me.config.MaxPositions {
		return nil, fmt.Errorf("max meme positions (%d) reached", me.config.MaxPositions)
	}

	// Normalize quantities
	qty, err := me.trader.NormalizeQty(longExchange, symbol, me.config.NotionalPerSideUSDT/longPx)
	if err != nil {
		return nil, fmt.Errorf("failed to normalize qty for %s on %s: %w", symbol, longExchange, err)
	}

	// Set leverage (meme coins typically 2-5x)
	if err := me.trader.SetLeverage(longExchange, symbol); err != nil {
		log.Printf("[WARNING] Failed to set leverage for %s on %s: %v", symbol, longExchange, err)
	}
	if err := me.trader.SetLeverage(shortExchange, symbol); err != nil {
		log.Printf("[WARNING] Failed to set leverage for %s on %s: %v", symbol, shortExchange, err)
	}

	// Place long order
	longFilled, longOrderID, err := me.trader.OpenLong(longExchange, symbol, qty, longPx)
	if err != nil || longFilled == 0 {
		log.Printf("[ERROR] Failed to open LONG %s on %s: %v (filled=%.4f)", symbol, longExchange, err, longFilled)
		return nil, fmt.Errorf("long leg failed: %w", err)
	}

	// Place short order
	shortFilled, shortOrderID, err := me.trader.OpenShort(shortExchange, symbol, qty, shortPx)
	if err != nil {
		log.Printf("[ERROR] Short order failed, unwinding long: %v", err)
		_, _, unwErr := me.trader.CloseLong(longExchange, symbol, longFilled, longPx)
		if unwErr != nil {
			log.Printf("[ERROR] Failed to unwind long leg: %v", unwErr)
		}
		return nil, fmt.Errorf("short leg failed, long unwound: %w", err)
	}

	// Handle fill mismatch
	actualQty := longFilled
	if shortFilled < longFilled {
		excess := longFilled - shortFilled
		_, _, trimErr := me.trader.CloseLong(longExchange, symbol, excess, longPx)
		if trimErr != nil {
			log.Printf("[WARNING] Failed to trim excess long: %v", trimErr)
		}
		actualQty = shortFilled
	} else if shortFilled > longFilled {
		excess := shortFilled - longFilled
		_, _, trimErr := me.trader.CloseShort(shortExchange, symbol, excess, shortPx)
		if trimErr != nil {
			log.Printf("[WARNING] Failed to trim excess short: %v", trimErr)
		}
		actualQty = longFilled
	}

	spread := (shortPx - longPx) / longPx * 100
	notional := actualQty * longPx

	pos := &MemePosition{
		Symbol:              symbol,
		LongExchange:        longExchange,
		ShortExchange:       shortExchange,
		EntryLongPx:         longPx,
		EntryShortPx:        shortPx,
		Qty:                 actualQty,
		Notional:            notional,
		EntrySpread:         spread,
		EntryTime:           time.Now(),
		AddCount:            0,
		LastAddSpread:       spread,
		HighestProfitSpread: spread,
		LowestProfitSpread:  spread,
	}

	me.positions[symbol] = pos
	log.Printf("[MEME-VOL] Opened %s: LONG %.4f @ %.6f on %s / SHORT %.4f @ %.6f on %s (spread=%.2f%%, vol=%.2f%%) [%s / %s]",
		symbol, actualQty, longPx, longExchange, actualQty, shortPx, shortExchange,
		spread, volatility*100, longOrderID, shortOrderID)

	return pos, nil
}

// ClosePosition closes an existing meme position
func (me *MemeVolatilityEngine) ClosePosition(symbol string, currentLongPx, currentShortPx float64, reason string) error {
	me.mu.Lock()
	pos, exists := me.positions[symbol]
	me.mu.Unlock()

	if !exists {
		return fmt.Errorf("no position for %s", symbol)
	}

	if me.trader == nil {
		currentSpread := (currentShortPx - currentLongPx) / currentLongPx * 100
		log.Printf("[DRY-RUN] Would close meme %s: LONG on %s / SHORT on %s (spread=%.2f%%, reason=%s)",
			symbol, pos.LongExchange, pos.ShortExchange, currentSpread, reason)
		me.mu.Lock()
		delete(me.positions, symbol)
		me.mu.Unlock()
		return nil
	}

	// Close long leg
	longClosed, _, longErr := me.trader.CloseLong(pos.LongExchange, symbol, pos.Qty, currentLongPx)
	if longErr != nil || longClosed == 0 {
		return fmt.Errorf("failed to close long: %w", longErr)
	}

	// Close short leg
	shortClosed, _, shortErr := me.trader.CloseShort(pos.ShortExchange, symbol, pos.Qty, currentShortPx)
	if shortErr != nil || shortClosed == 0 {
		// Restore long if short close fails
		_, _, restErr := me.trader.OpenLong(pos.LongExchange, symbol, longClosed, currentLongPx)
		if restErr != nil {
			log.Printf("[ERROR] Failed to restore long after short close failure: %v", restErr)
		}
		return fmt.Errorf("failed to close short: %w", shortErr)
	}

	// Calculate realized PnL
	closedQty := longClosed
	if shortClosed < longClosed {
		closedQty = shortClosed
	}

	realizedPnL := (pos.EntryShortPx - pos.EntryLongPx) * closedQty
	holdTime := time.Since(pos.EntryTime)
	currentSpread := (currentShortPx - currentLongPx) / currentLongPx * 100

	me.mu.Lock()
	me.totalRealizedPnL += realizedPnL
	me.closedTradeCount++
	delete(me.positions, symbol)
	me.mu.Unlock()

	log.Printf("[MEME-VOL] Closed %s: closed %.4f units with PnL=%.4f USDT (spread=%.2f%%, hold=%.1fs, reason=%s, cumulative PnL=%.2f, trades=%d)",
		symbol, closedQty, realizedPnL, currentSpread, holdTime.Seconds(), reason, me.totalRealizedPnL, me.closedTradeCount)

	return nil
}

// GetPositions returns a snapshot of all open meme positions
func (me *MemeVolatilityEngine) GetPositions() map[string]*MemePosition {
	me.mu.Lock()
	defer me.mu.Unlock()

	result := make(map[string]*MemePosition)
	for k, v := range me.positions {
		result[k] = v
	}
	return result
}

// GetTotalRealizedPnL returns cumulative PnL from closed positions
func (me *MemeVolatilityEngine) GetTotalRealizedPnL() float64 {
	me.mu.Lock()
	defer me.mu.Unlock()
	return me.totalRealizedPnL
}

// GetClosedTradeCount returns the number of closed meme positions
func (me *MemeVolatilityEngine) GetClosedTradeCount() int {
	me.mu.Lock()
	defer me.mu.Unlock()
	return me.closedTradeCount
}

// GetVolatilitySnapshot returns volatility data for a symbol
func (me *MemeVolatilityEngine) GetVolatilitySnapshot(symbol string) *VolatilitySnapshot {
	me.mu.Lock()
	defer me.mu.Unlock()

	if vs, exists := me.volatilityData[symbol]; exists {
		return vs
	}
	return nil
}
