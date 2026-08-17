// internal/strategy/strategy.go
package strategy

import (
	"fmt"
	"log"
	"math"
	"sync"
	"time"
)

// Position represents a simulated (dry-run) delta-neutral arbitrage pair trade:
// long the cheap exchange, short the expensive exchange, 1x leverage.
// EntryLongPx/EntryShortPx/Qty/Notional are running weighted averages across
// the initial entry plus any subsequent adds (see Engine.addToPosition).
type Position struct {
	Symbol            string
	LongExchange      string
	ShortExchange     string
	EntryLongPx       float64 // weighted-average long entry price across all fills
	EntryShortPx      float64 // weighted-average short entry price across all fills
	Qty               float64 // total units across all fills, sized from Notional/EntryLongPx
	Notional          float64 // total notional across all fills
	EntrySpread       float64 // divergence % at the very first entry
	EntryTime         time.Time
	LastStatusLog     time.Time // throttles "still waiting for profitable exit" logs
	AddCount          int       // number of times funds have been added beyond the initial entry
	LastAddDivergence float64   // divergence % at the most recent entry/add; further widening past this triggers another add
}

// Trader places real orders on an exchange. Implementations translate the
// abstract long/short open/close calls into that exchange's specific order
// API (e.g. Bybit one-way Buy/Sell vs BingX hedge-mode LONG/SHORT).
//
// Each method blocks until the order's fill is confirmed against the
// exchange's own order-status endpoint and returns the actual filled
// quantity (which may be less than requested, or zero, if the order didn't
// fully fill before a timeout). Callers must use the returned filledQty -
// not the requested qty - for bookkeeping: trusting "the exchange accepted
// the order" as "the exchange filled the order" is what previously let a
// cancelled-but-logged-as-closed order desync the engine's position map
// from real exchange state, leaving a naked, untracked position open.
type Trader interface {
	SetLeverage(exchange, symbol string) error
	NormalizeQty(exchange, symbol string, qty float64) (float64, error)
	OpenLong(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error)
	OpenShort(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error)
	CloseLong(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error)
	CloseShort(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error)
}

// Engine tracks open positions and decides when to enter/exit based on the
// price divergence ("spread") between the same future on two exchanges.
//
// Exit strategy: to book the full (100%) available profit, a position is only
// closed once the divergence has fully converged - i.e. the cheap/expensive
// exchanges for that symbol flip relative to entry, meaning the spread has
// crossed back through zero. The close decision fires the instant that
// crossover is detected (rather than waiting for a partial threshold), so the
// position is exited before the spread swings further against it.
// A small near-zero fallback threshold also closes the trade if it stalls
// very close to full convergence without a clean crossover.
//
// Averaging-in: there is NO stop-loss. Instead, if a position hasn't
// converged and divergence widens further past the level of the last entry/
// add, the engine adds another same-size fill (long the cheap exchange /
// short the expensive exchange again) to average the entry price, up to
// maxAdds times per symbol. This trades bounded, known risk (a hard %
// stop-loss) for unbounded capital commitment to a single symbol in exchange
// for averaging down toward an eventual profitable convergence - it assumes
// convergence eventually happens, which is not guaranteed for every symbol.
//
// If trader is nil, the engine is DRY-RUN only: it never places real orders,
// it just logs the trades it would have made. If trader is set, open/close/
// add decisions place real limit orders via that Trader.
type Engine struct {
	mu                 sync.Mutex
	positions          map[string]*Position
	maxPositions       int
	entryThreshold     float64 // % divergence required to open a position
	convergenceEpsilon float64 // % divergence fallback floor treated as full convergence
	notionalPerSide    float64 // USDT notional per leg (10% of base capital), also the size of each add
	leverage           float64
	maxAdds            int     // max number of times funds can be added to a diverging position before pausing further adds
	totalRealizedPnL   float64 // cumulative PnL of all closed trades
	closedTradeCount   int
	trader             Trader // nil => dry-run only
}

// NewEngine builds an arbitrage engine. baseCapital is the reference account
// size used to size each trade (notionalPerSide = baseCapital * sizePct).
// maxAdds caps how many times a diverging position can have funds added
// (averaging the entry price) before further adds are paused; there is no
// stop-loss, so a position stays open - and can keep growing up to maxAdds -
// until it converges profitably.
// Pass a nil trader for dry-run only (default, safe); pass a real Trader
// implementation to place live orders.
func NewEngine(maxPositions int, entryThresholdPct, convergenceEpsilonPct, baseCapital, sizePct, leverage float64, maxAdds int, trader Trader) *Engine {
	return &Engine{
		positions:          make(map[string]*Position),
		maxPositions:       maxPositions,
		entryThreshold:     entryThresholdPct,
		convergenceEpsilon: convergenceEpsilonPct,
		notionalPerSide:    baseCapital * sizePct,
		leverage:           leverage,
		maxAdds:            maxAdds,
		trader:             trader,
	}
}

// AdoptExistingPosition seeds the engine with a delta-neutral position that
// already exists on both exchanges (discovered via a startup reconciliation
// scan against real exchange state) rather than one just opened by
// openPosition. This lets the engine resume managing (adding to / closing)
// a position left over from a prior process instance, instead of leaving it
// permanently untracked - which is what silently happens on every restart
// without this: the exchanges keep the real position open, but a fresh
// engine's empty in-memory map means Evaluate() never sees it again.
//
// longPx/shortPx should be the exchange-reported average entry price for
// each leg (not the current market price), so PnL is computed against the
// real cost basis. qty should be the matched (min of both legs') size. The
// true original entry time and add count are unknown, so EntryTime defaults
// to now and AddCount to 0 - this only affects display/logging, not
// correctness of the convergence/PnL decision itself.
func (e *Engine) AdoptExistingPosition(symbol, longExchange string, longPx float64, shortExchange string, shortPx float64, qty float64) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if _, exists := e.positions[symbol]; exists {
		return
	}

	entrySpread := math.Abs((shortPx-longPx)/longPx) * 100
	pos := &Position{
		Symbol:            symbol,
		LongExchange:      longExchange,
		ShortExchange:     shortExchange,
		EntryLongPx:       longPx,
		EntryShortPx:      shortPx,
		Qty:               qty,
		Notional:          qty * longPx,
		EntrySpread:       entrySpread,
		EntryTime:         time.Now(),
		AddCount:          0,
		LastAddDivergence: entrySpread,
	}
	e.positions[symbol] = pos
	log.Printf("[RECONCILE] %s: adopted existing position - LONG %s @ %.6f / SHORT %s @ %.6f qty=%.6f notional=$%.2f", symbol, longExchange, longPx, shortExchange, shortPx, qty, pos.Notional)
}

// Evaluate is called on every price tick for a symbol. It opens a simulated
// position when divergence crosses the entry threshold (if capacity allows),
// and closes an open position once full convergence is reached (cheap/
// expensive exchanges flip, or divergence stalls at the near-zero floor)
// AND the resulting PnL is non-negative. If PnL is still negative when
// convergence is reached, the position stays open and the SAME divergence/
// convergence checks keep re-running on every subsequent tick, until a
// convergence point is finally reached with non-negative PnL.
//
// There is no stop-loss: while a position hasn't converged, if divergence
// widens further past the level of the last entry/add, another same-size
// fill is added (averaging the entry price), up to maxAdds times per symbol.
func (e *Engine) Evaluate(symbol, cheapExchange string, cheapPrice float64, expensiveExchange string, expensivePrice float64, spreadPct float64) {
	e.mu.Lock()
	defer e.mu.Unlock()

	divergence := spreadPct
	if divergence < 0 {
		divergence = -divergence
	}

	pos, open := e.positions[symbol]

	if open {
		crossedOver := cheapExchange != pos.LongExchange
		stalledNearZero := divergence <= e.convergenceEpsilon
		switch {
		case crossedOver:
			e.closePosition(symbol, pos, cheapExchange, cheapPrice, expensiveExchange, expensivePrice, "full convergence: spread crossed zero")
			return
		case stalledNearZero:
			e.closePosition(symbol, pos, cheapExchange, cheapPrice, expensiveExchange, expensivePrice, "near-zero convergence floor reached")
			return
		}

		// Not converging: average in if divergence has widened further past
		// the last entry/add point and the per-symbol add cap isn't reached.
		if divergence > pos.LastAddDivergence && pos.AddCount < e.maxAdds {
			e.addToPosition(symbol, pos, cheapExchange, cheapPrice, expensiveExchange, expensivePrice, divergence)
		}
		return
	}

	if divergence >= e.entryThreshold && len(e.positions) < e.maxPositions {
		e.openPosition(symbol, cheapExchange, cheapPrice, expensiveExchange, expensivePrice, spreadPct)
	}
}

func (e *Engine) openPosition(symbol, longExchange string, longPx float64, shortExchange string, shortPx float64, entrySpread float64) {
	qty := e.notionalPerSide / longPx
	if e.trader != nil {
		normalizedQty, err := e.normalizedPairQty(symbol, longExchange, shortExchange, qty)
		if err != nil {
			log.Printf("[LIVE OPEN FAILED] %s: quantity normalization error: %v", symbol, err)
			return
		}
		qty = normalizedQty
	}

	var longOrderID, shortOrderID string
	if e.trader != nil {
		if err := e.trader.SetLeverage(longExchange, symbol); err != nil {
			log.Printf("[LIVE OPEN FAILED] %s: SetLeverage(%s) error: %v", symbol, longExchange, err)
			return
		}
		if err := e.trader.SetLeverage(shortExchange, symbol); err != nil {
			log.Printf("[LIVE OPEN FAILED] %s: SetLeverage(%s) error: %v", symbol, shortExchange, err)
			return
		}

		longFilled, lOrderID, err := e.trader.OpenLong(longExchange, symbol, qty, longPx)
		longOrderID = lOrderID
		if err != nil || longFilled <= 0 {
			log.Printf("[LIVE OPEN FAILED] %s: OpenLong(%s) confirmed-fill error: %v (filledQty=%.6f)", symbol, longExchange, err, longFilled)
			if longFilled > 0 {
				// Order partially filled before timing out/being cancelled:
				// unwind that partial fill rather than leave a naked long.
				if _, _, closeErr := e.trader.CloseLong(longExchange, symbol, longFilled, longPx); closeErr != nil {
					log.Printf("[LIVE UNWIND FAILED] %s: could not unwind partial long fill on %s: %v - MANUAL INTERVENTION REQUIRED", symbol, longExchange, closeErr)
				}
			}
			return
		}

		shortFilled, sOrderID, err := e.trader.OpenShort(shortExchange, symbol, longFilled, shortPx)
		shortOrderID = sOrderID
		if err != nil || shortFilled <= 0 {
			// Long leg filled but short leg didn't: unwind the long leg
			// immediately to avoid holding naked directional exposure.
			log.Printf("[LIVE OPEN FAILED] %s: OpenShort(%s) confirmed-fill error: %v (filledQty=%.6f) - unwinding long leg on %s", symbol, shortExchange, err, shortFilled, longExchange)
			if _, _, closeErr := e.trader.CloseLong(longExchange, symbol, longFilled, longPx); closeErr != nil {
				log.Printf("[LIVE UNWIND FAILED] %s: could not close stray long leg on %s: %v - MANUAL INTERVENTION REQUIRED", symbol, longExchange, closeErr)
			}
			return
		}

		if shortFilled < longFilled {
			// Short leg only partially filled relative to the long: trim the
			// excess long down to match, so both legs stay hedged 1:1.
			excess := longFilled - shortFilled
			log.Printf("[LIVE OPEN] %s: short leg only filled %.6f/%.6f - trimming excess long %.6f on %s", symbol, shortFilled, longFilled, excess, longExchange)
			if _, _, closeErr := e.trader.CloseLong(longExchange, symbol, excess, longPx); closeErr != nil {
				log.Printf("[LIVE UNWIND FAILED] %s: could not trim excess long on %s: %v - MANUAL INTERVENTION REQUIRED", symbol, longExchange, closeErr)
			}
		}

		qty = shortFilled
		if longFilled < qty {
			qty = longFilled
		}

		log.Printf("[LIVE OPEN] %s: LONG %s @ %.6f (order %s) | SHORT %s @ %.6f (order %s) | qty=%.6f notional=$%.2f leverage=1x entrySpread=%.4f%%",
			symbol, longExchange, longPx, longOrderID, shortExchange, shortPx, shortOrderID, qty, qty*longPx, entrySpread)
	} else {
		log.Printf("[DRY-RUN OPEN] %s: LONG %s @ %.6f | SHORT %s @ %.6f | qty=%.6f notional=$%.2f leverage=%.0fx entrySpread=%.4f%%",
			symbol, longExchange, longPx, shortExchange, shortPx, qty, e.notionalPerSide, e.leverage, entrySpread)
	}

	absEntrySpread := entrySpread
	if absEntrySpread < 0 {
		absEntrySpread = -absEntrySpread
	}

	pos := &Position{
		Symbol:            symbol,
		LongExchange:      longExchange,
		ShortExchange:     shortExchange,
		EntryLongPx:       longPx,
		EntryShortPx:      shortPx,
		Qty:               qty,
		Notional:          qty * longPx,
		EntrySpread:       entrySpread,
		EntryTime:         time.Now(),
		AddCount:          0,
		LastAddDivergence: absEntrySpread,
	}
	e.positions[symbol] = pos
}

// addToPosition averages more capital into an existing, not-yet-converged
// position: it opens another same-size fill (long the cheap exchange / short
// the expensive exchange again, at current prices) and folds it into the
// position's running weighted-average entry prices, qty, and notional. This
// is the "no stop-loss, average down instead" behavior: called from
// Evaluate only when divergence has widened further past the previous
// entry/add point and the per-symbol maxAdds cap hasn't been reached.
func (e *Engine) addToPosition(symbol string, pos *Position, cheapExchange string, cheapPrice float64, expensiveExchange string, expensivePrice float64, divergence float64) {
	// Since we only get here when the position hasn't crossed over, cheap/
	// expensive still align with long/short respectively.
	longPx := priceForExchange(pos.LongExchange, cheapExchange, cheapPrice, expensiveExchange, expensivePrice)
	shortPx := priceForExchange(pos.ShortExchange, cheapExchange, cheapPrice, expensiveExchange, expensivePrice)

	addNotional := e.notionalPerSide
	addQty := addNotional / longPx
	if e.trader != nil {
		normalizedQty, err := e.normalizedPairQty(symbol, pos.LongExchange, pos.ShortExchange, addQty)
		if err != nil {
			log.Printf("[LIVE ADD FAILED] %s: quantity normalization error: %v", symbol, err)
			return
		}
		addQty = normalizedQty
	}

	if e.trader != nil {
		longFilled, longOrderID, err := e.trader.OpenLong(pos.LongExchange, symbol, addQty, longPx)
		if err != nil || longFilled <= 0 {
			log.Printf("[LIVE ADD FAILED] %s: OpenLong(%s) confirmed-fill error: %v (filledQty=%.6f)", symbol, pos.LongExchange, err, longFilled)
			if longFilled > 0 {
				if _, _, closeErr := e.trader.CloseLong(pos.LongExchange, symbol, longFilled, longPx); closeErr != nil {
					log.Printf("[LIVE UNWIND FAILED] %s: could not unwind partial add long fill on %s: %v - MANUAL INTERVENTION REQUIRED", symbol, pos.LongExchange, closeErr)
				}
			}
			return
		}
		shortFilled, shortOrderID, err := e.trader.OpenShort(pos.ShortExchange, symbol, longFilled, shortPx)
		if err != nil || shortFilled <= 0 {
			log.Printf("[LIVE ADD FAILED] %s: OpenShort(%s) confirmed-fill error: %v (filledQty=%.6f) - unwinding added long leg on %s", symbol, pos.ShortExchange, err, shortFilled, pos.LongExchange)
			if _, _, closeErr := e.trader.CloseLong(pos.LongExchange, symbol, longFilled, longPx); closeErr != nil {
				log.Printf("[LIVE UNWIND FAILED] %s: could not close stray added long leg on %s: %v - MANUAL INTERVENTION REQUIRED", symbol, pos.LongExchange, closeErr)
			}
			return
		}

		if shortFilled < longFilled {
			excess := longFilled - shortFilled
			log.Printf("[LIVE ADD] %s: short leg only filled %.6f/%.6f - trimming excess added long %.6f on %s", symbol, shortFilled, longFilled, excess, pos.LongExchange)
			if _, _, closeErr := e.trader.CloseLong(pos.LongExchange, symbol, excess, longPx); closeErr != nil {
				log.Printf("[LIVE UNWIND FAILED] %s: could not trim excess added long on %s: %v - MANUAL INTERVENTION REQUIRED", symbol, pos.LongExchange, closeErr)
			}
		}

		addQty = shortFilled
		if longFilled < addQty {
			addQty = longFilled
		}
		addNotional = addQty * longPx

		log.Printf("[LIVE ADD] %s: add #%d/%d - LONG %s @ %.6f (order %s) | SHORT %s @ %.6f (order %s) | addQty=%.6f addNotional=$%.2f divergence=%.4f%%",
			symbol, pos.AddCount+1, e.maxAdds, pos.LongExchange, longPx, longOrderID, pos.ShortExchange, shortPx, shortOrderID, addQty, addNotional, divergence)
	} else {
		log.Printf("[DRY-RUN ADD] %s: add #%d/%d - LONG %s @ %.6f | SHORT %s @ %.6f | addQty=%.6f addNotional=$%.2f divergence=%.4f%%",
			symbol, pos.AddCount+1, e.maxAdds, pos.LongExchange, longPx, pos.ShortExchange, shortPx, addQty, addNotional, divergence)
	}

	// Fold the new fill into the running weighted-average entry prices.
	priorQty := pos.Qty
	newQty := priorQty + addQty
	pos.EntryLongPx = (pos.EntryLongPx*priorQty + longPx*addQty) / newQty
	pos.EntryShortPx = (pos.EntryShortPx*priorQty + shortPx*addQty) / newQty
	pos.Qty = newQty
	pos.Notional += addNotional
	pos.AddCount++
	pos.LastAddDivergence = divergence
}

func (e *Engine) closePosition(symbol string, pos *Position, cheapExchange string, cheapPrice float64, expensiveExchange string, expensivePrice float64, reason string) {
	// Match current prices back to the exchange each leg was opened on,
	// since which exchange is "cheap"/"expensive" now may have flipped.
	exitLongPx := priceForExchange(pos.LongExchange, cheapExchange, cheapPrice, expensiveExchange, expensivePrice)
	exitShortPx := priceForExchange(pos.ShortExchange, cheapExchange, cheapPrice, expensiveExchange, expensivePrice)

	closeQty := pos.Qty
	if e.trader != nil {
		normalizedQty, err := e.normalizedPairQty(symbol, pos.LongExchange, pos.ShortExchange, closeQty)
		if err != nil {
			log.Printf("[LIVE CLOSE FAILED] %s: quantity normalization error: %v", symbol, err)
			return
		}
		closeQty = normalizedQty
	}

	pnlLong := pos.Qty * (exitLongPx - pos.EntryLongPx)
	pnlShort := pos.Qty * (pos.EntryShortPx - exitShortPx)
	totalPnL := pnlLong + pnlShort

	// Never voluntarily book a loss on a convergence exit: hold the position
	// open and keep re-applying the same divergence/convergence/add checks
	// on later ticks until PnL turns non-negative. There is no stop-loss to
	// bypass this - see addToPosition for how divergence widening is
	// handled instead.
	if totalPnL < 0 {
		if time.Since(pos.LastStatusLog) >= 5*time.Second {
			pos.LastStatusLog = time.Now()
			holdTag := "DRY-RUN HOLD"
			if e.trader != nil {
				holdTag = "LIVE HOLD"
			}
			log.Printf("[%s] %s: unrealized PnL=$%.4f, still waiting for a non-negative convergence exit (held=%s, adds=%d/%d)",
				holdTag, symbol, totalPnL, time.Since(pos.EntryTime).Round(time.Second), pos.AddCount, e.maxAdds)
		}
		return
	}

	pnlPct := (totalPnL / pos.Notional) * 100

	if e.trader != nil {
		longFilled, longOrderID, err := e.trader.CloseLong(pos.LongExchange, symbol, closeQty, exitLongPx)
		if err != nil || longFilled <= 0 {
			log.Printf("[LIVE CLOSE FAILED] %s: CloseLong(%s) confirmed-fill error: %v (filledQty=%.6f) - position still open, will retry", symbol, pos.LongExchange, err, longFilled)
			return
		}
		// longFilled may be less than closeQty if the close order only
		// partially filled before timing out. Close the SAME confirmed
		// amount on the short leg so both legs stay matched - never assume
		// the originally requested closeQty went through on both sides.
		shortFilled, shortOrderID, err := e.trader.CloseShort(pos.ShortExchange, symbol, longFilled, exitShortPx)
		if err != nil || shortFilled <= 0 {
			// Long leg's reduction is already confirmed real on the
			// exchange, but the matching short reduction didn't happen.
			// Restore the hedge by reopening the long leg for the amount
			// that was reduced, rather than leaving the position
			// permanently untracked/imbalanced.
			log.Printf("[LIVE CLOSE FAILED] %s: CloseShort(%s) confirmed-fill error: %v (filledQty=%.6f) - long leg reduced by %.6f with no matching short reduction, attempting to restore hedge", symbol, pos.ShortExchange, err, shortFilled, longFilled)
			restoredQty, _, reopenErr := e.trader.OpenLong(pos.LongExchange, symbol, longFilled, exitLongPx)
			if reopenErr != nil || restoredQty < longFilled {
				log.Printf("[LIVE UNWIND FAILED] %s: could not fully restore long leg on %s (restored %.6f/%.6f): %v - MANUAL INTERVENTION REQUIRED, position may be under-hedged", symbol, pos.LongExchange, restoredQty, longFilled, reopenErr)
			}
			return
		}

		matchedQty := shortFilled
		if longFilled < matchedQty {
			matchedQty = longFilled
		}
		if shortFilled < longFilled {
			// Short only partially matched the long reduction: restore the
			// long leg for the unmatched remainder so both legs stay equal.
			shortfall := longFilled - shortFilled
			log.Printf("[LIVE CLOSE] %s: short leg only closed %.6f/%.6f - restoring long leg by %.6f to stay hedged", symbol, shortFilled, longFilled, shortfall)
			if restoredQty, _, reopenErr := e.trader.OpenLong(pos.LongExchange, symbol, shortfall, exitLongPx); reopenErr != nil || restoredQty < shortfall {
				log.Printf("[LIVE UNWIND FAILED] %s: could not fully restore long leg shortfall on %s (restored %.6f/%.6f): %v - MANUAL INTERVENTION REQUIRED", symbol, pos.LongExchange, restoredQty, shortfall, reopenErr)
			}
		}

		// Realize PnL only for the confirmed, matched quantity - not the
		// originally requested closeQty.
		matchedPnL := matchedQty*(exitLongPx-pos.EntryLongPx) + matchedQty*(pos.EntryShortPx-exitShortPx)
		matchedPnLPct := (matchedPnL / (matchedQty * pos.EntryLongPx)) * 100
		e.totalRealizedPnL += matchedPnL
		e.closedTradeCount++

		remainingQty := pos.Qty - matchedQty
		if remainingQty <= 1e-9 {
			log.Printf("[LIVE CLOSE] %s: LONG %s exit @ %.6f (order %s) | SHORT %s exit @ %.6f (order %s) | held=%s | adds=%d | PnL=$%.4f (%.4f%%) | reason=%s | netRealizedPnL=$%.4f (%d trades)",
				symbol, pos.LongExchange, exitLongPx, longOrderID, pos.ShortExchange, exitShortPx, shortOrderID,
				time.Since(pos.EntryTime).Round(time.Second), pos.AddCount, matchedPnL, matchedPnLPct, reason, e.totalRealizedPnL, e.closedTradeCount)
			delete(e.positions, symbol)
			return
		}

		// Only part of the position closed (the close order didn't fully
		// fill): keep the remainder open at its original entry prices and
		// let the next tick retry closing what's left.
		log.Printf("[LIVE PARTIAL CLOSE] %s: LONG %s exit @ %.6f (order %s) | SHORT %s exit @ %.6f (order %s) | closedQty=%.6f remainingQty=%.6f | PnL=$%.4f (%.4f%%) | reason=%s | netRealizedPnL=$%.4f (%d trades)",
			symbol, pos.LongExchange, exitLongPx, longOrderID, pos.ShortExchange, exitShortPx, shortOrderID,
			matchedQty, remainingQty, matchedPnL, matchedPnLPct, reason, e.totalRealizedPnL, e.closedTradeCount)
		pos.Qty = remainingQty
		pos.Notional = remainingQty * pos.EntryLongPx
		return
	} else {
		e.totalRealizedPnL += totalPnL
		e.closedTradeCount++
		log.Printf("[DRY-RUN CLOSE] %s: LONG %s exit @ %.6f | SHORT %s exit @ %.6f | held=%s | adds=%d | PnL=$%.4f (%.4f%%) | reason=%s | netRealizedPnL=$%.4f (%d trades)",
			symbol, pos.LongExchange, exitLongPx, pos.ShortExchange, exitShortPx,
			time.Since(pos.EntryTime).Round(time.Second), pos.AddCount, totalPnL, pnlPct, reason, e.totalRealizedPnL, e.closedTradeCount)
	}

	delete(e.positions, symbol)
}

// NetRealizedPnL returns the cumulative PnL of all closed trades and the
// number of trades closed so far.
func (e *Engine) NetRealizedPnL() (float64, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.totalRealizedPnL, e.closedTradeCount
}

func priceForExchange(target, exchangeA string, priceA float64, exchangeB string, priceB float64) float64 {
	if target == exchangeA {
		return priceA
	}
	if target == exchangeB {
		return priceB
	}
	// Exchange not present in the current tick (rare); fall back to A.
	return priceA
}

func (e *Engine) normalizedPairQty(symbol, longExchange, shortExchange string, qty float64) (float64, error) {
	longQty, err := e.trader.NormalizeQty(longExchange, symbol, qty)
	if err != nil {
		return 0, err
	}
	shortQty, err := e.trader.NormalizeQty(shortExchange, symbol, qty)
	if err != nil {
		return 0, err
	}

	common := longQty
	if shortQty < common {
		common = shortQty
	}

	for i := 0; i < 3; i++ {
		longQty, err = e.trader.NormalizeQty(longExchange, symbol, common)
		if err != nil {
			return 0, err
		}
		shortQty, err = e.trader.NormalizeQty(shortExchange, symbol, common)
		if err != nil {
			return 0, err
		}

		next := longQty
		if shortQty < next {
			next = shortQty
		}
		if absFloat(next-common) < 1e-12 {
			return next, nil
		}
		common = next
	}

	return common, nil
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// OpenCount returns the number of currently open simulated positions.
func (e *Engine) OpenCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.positions)
}

// Summary returns a human-readable snapshot of all open positions.
func (e *Engine) Summary() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.positions) == 0 {
		return "no open positions"
	}
	out := ""
	for symbol, pos := range e.positions {
		out += fmt.Sprintf("%s(long %s/short %s) ", symbol, pos.LongExchange, pos.ShortExchange)
	}
	return out
}
