package strategy

import "testing"

type qtyRecordingTrader struct {
	longNorm  float64
	shortNorm float64

	// Optional overrides to simulate partial/failed fills per call index.
	openLongFillQtys   []float64 // if set, overrides the returned filled qty per call (in order)
	openShortFillQtys  []float64
	closeShortFillQtys []float64

	openLongQtys   []float64
	openShortQtys  []float64
	closeLongQtys  []float64
	closeShortQtys []float64
}

func (t *qtyRecordingTrader) SetLeverage(exchange, symbol string) error { return nil }

func (t *qtyRecordingTrader) NormalizeQty(exchange, symbol string, qty float64) (float64, error) {
	switch exchange {
	case "Bybit":
		return t.longNorm, nil
	case "BingX":
		return t.shortNorm, nil
	default:
		return qty, nil
	}
}

func (t *qtyRecordingTrader) OpenLong(exchange, symbol string, qty, price float64) (float64, string, error) {
	idx := len(t.openLongQtys)
	t.openLongQtys = append(t.openLongQtys, qty)
	filled := qty
	if idx < len(t.openLongFillQtys) {
		filled = t.openLongFillQtys[idx]
	}
	return filled, "long-order", nil
}

func (t *qtyRecordingTrader) OpenShort(exchange, symbol string, qty, price float64) (float64, string, error) {
	idx := len(t.openShortQtys)
	t.openShortQtys = append(t.openShortQtys, qty)
	filled := qty
	if idx < len(t.openShortFillQtys) {
		filled = t.openShortFillQtys[idx]
	}
	return filled, "short-order", nil
}

func (t *qtyRecordingTrader) CloseLong(exchange, symbol string, qty, price float64) (float64, string, error) {
	t.closeLongQtys = append(t.closeLongQtys, qty)
	return qty, "close-long", nil
}

func (t *qtyRecordingTrader) CloseShort(exchange, symbol string, qty, price float64) (float64, string, error) {
	idx := len(t.closeShortQtys)
	t.closeShortQtys = append(t.closeShortQtys, qty)
	filled := qty
	if idx < len(t.closeShortFillQtys) {
		filled = t.closeShortFillQtys[idx]
	}
	return filled, "close-short", nil
}

func TestOpenPositionUsesCommonNormalizedQty(t *testing.T) {
	trader := &qtyRecordingTrader{longNorm: 1.234, shortNorm: 1.23}
	engine := NewEngine(3, 0.5, 0.02, 100, 0.1, 1, 5, trader)

	engine.openPosition("ACE", "Bybit", 10, "BingX", 11, 1.2)

	if got := len(trader.openLongQtys); got != 1 {
		t.Fatalf("expected one long order, got %d", got)
	}
	if got := len(trader.openShortQtys); got != 1 {
		t.Fatalf("expected one short order, got %d", got)
	}
	if trader.openLongQtys[0] != 1.23 {
		t.Fatalf("expected normalized long qty 1.23, got %.6f", trader.openLongQtys[0])
	}
	if trader.openShortQtys[0] != 1.23 {
		t.Fatalf("expected normalized short qty 1.23, got %.6f", trader.openShortQtys[0])
	}

	pos := engine.positions["ACE"]
	if pos == nil {
		t.Fatal("expected position to be stored")
	}
	if pos.Qty != 1.23 {
		t.Fatalf("expected stored qty 1.23, got %.6f", pos.Qty)
	}
}

func TestAddToPositionUsesCommonNormalizedQty(t *testing.T) {
	trader := &qtyRecordingTrader{longNorm: 2.345, shortNorm: 2.34}
	engine := NewEngine(3, 0.5, 0.02, 100, 0.1, 1, 5, trader)
	pos := &Position{
		Symbol:        "ACE",
		LongExchange:  "Bybit",
		ShortExchange: "BingX",
		Qty:           1.0,
		Notional:      10,
	}
	engine.positions["ACE"] = pos

	engine.addToPosition("ACE", pos, "BingX", 1.0, "Bybit", 1.1, 2.0)

	if got := len(trader.openLongQtys); got != 1 {
		t.Fatalf("expected one long add order, got %d", got)
	}
	if got := len(trader.openShortQtys); got != 1 {
		t.Fatalf("expected one short add order, got %d", got)
	}
	if trader.openLongQtys[0] != 2.34 {
		t.Fatalf("expected normalized add long qty 2.34, got %.6f", trader.openLongQtys[0])
	}
	if trader.openShortQtys[0] != 2.34 {
		t.Fatalf("expected normalized add short qty 2.34, got %.6f", trader.openShortQtys[0])
	}
	if pos.Qty != 3.34 {
		t.Fatalf("expected updated position qty 3.34, got %.6f", pos.Qty)
	}
}

// TestOpenPositionUnwindsOnShortPartialFill verifies that if the short leg
// only partially fills relative to the confirmed long fill, the engine trims
// the excess long back down so the stored position never ends up with
// mismatched leg sizes (the root cause of a naked/unhedged position).
func TestOpenPositionUnwindsOnShortPartialFill(t *testing.T) {
	trader := &qtyRecordingTrader{
		longNorm:          10,
		shortNorm:         10,
		openShortFillQtys: []float64{6}, // short only fills 6 of the requested 10
	}
	engine := NewEngine(3, 0.5, 0.02, 100, 0.1, 1, 5, trader)

	engine.openPosition("ACE", "Bybit", 1.0, "BingX", 1.0, 1.2)

	pos := engine.positions["ACE"]
	if pos == nil {
		t.Fatal("expected position to be stored")
	}
	if pos.Qty != 6 {
		t.Fatalf("expected position trimmed to matched qty 6, got %.6f", pos.Qty)
	}
	if len(trader.closeLongQtys) != 1 || trader.closeLongQtys[0] != 4 {
		t.Fatalf("expected excess long of 4 to be unwound, got %v", trader.closeLongQtys)
	}
}

// TestClosePositionPartialFillKeepsRemainderOpen verifies that if the close
// order for a position only partially fills, the engine reduces the
// position's tracked Qty by exactly the confirmed matched amount and leaves
// the rest open for a retry, instead of deleting the whole position (which
// previously desynced the engine's bookkeeping from real exchange state).
func TestClosePositionPartialFillKeepsRemainderOpen(t *testing.T) {
	trader := &qtyRecordingTrader{
		longNorm:  10,
		shortNorm: 10,
	}
	// CloseLong itself returns exactly what was requested (qty), so drive
	// the partial scenario via a lower closeShortFillQtys value.
	trader.closeShortFillQtys = []float64{4}

	engine := NewEngine(3, 0.5, 0.02, 100, 0.1, 1, 5, trader)
	pos := &Position{
		Symbol:        "ACE",
		LongExchange:  "Bybit",
		ShortExchange: "BingX",
		EntryLongPx:   1.0,
		EntryShortPx:  1.0,
		Qty:           10,
		Notional:      10,
	}
	engine.positions["ACE"] = pos

	// exit prices favorable so totalPnL >= 0 and close proceeds
	engine.closePosition("ACE", pos, "Bybit", 1.1, "BingX", 0.9, "test convergence")

	if _, stillOpen := engine.positions["ACE"]; !stillOpen {
		t.Fatal("expected position to remain open after a partial close")
	}
	if pos.Qty != 6 {
		t.Fatalf("expected remaining qty 6 after partial close of 4, got %.6f", pos.Qty)
	}
}
