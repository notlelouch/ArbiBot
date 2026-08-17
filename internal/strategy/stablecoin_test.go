// internal/strategy/stablecoin_test.go
package strategy

import (
	"testing"
)

// MockTraderForStablecoin mocks the Trader interface for testing stablecoin operations
type MockTraderForStablecoin struct {
	openLongQty   float64
	openShortQty  float64
	closeLongQty  float64
	closeShortQty float64
}

func (m *MockTraderForStablecoin) SetLeverage(exchange, symbol string) error {
	return nil
}

func (m *MockTraderForStablecoin) NormalizeQty(exchange, symbol string, qty float64) (float64, error) {
	return qty, nil
}

func (m *MockTraderForStablecoin) OpenLong(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error) {
	m.openLongQty = qty
	return qty, "order-long-1", nil
}

func (m *MockTraderForStablecoin) OpenShort(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error) {
	m.openShortQty = qty
	return qty, "order-short-1", nil
}

func (m *MockTraderForStablecoin) CloseLong(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error) {
	m.closeLongQty = qty
	return qty, "order-close-long-1", nil
}

func (m *MockTraderForStablecoin) CloseShort(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error) {
	m.closeShortQty = qty
	return qty, "order-close-short-1", nil
}

func TestStablecoinEvaluatePegDeviation(t *testing.T) {
	cfg := StablecoinConfig{
		EntryThreshold:      0.003,
		ExitThreshold:       0.0005,
		MaxPositions:        5,
		NotionalPerSideUSDT: 1000,
		MaxAdds:             3,
		Symbols:             []string{"USDC", "USDT"},
	}
	engine := NewStablecoinEngine(cfg, nil)

	// Test positive deviation (cheap exchange is underpriced)
	deviation := engine.EvaluatePegDeviation(0.995, 1.000)
	if deviation > 0 {
		t.Logf("Positive deviation: %.6f (cheap is underpriced)", deviation)
	}

	// Test negative deviation (cheap exchange is overpriced)
	deviation = engine.EvaluatePegDeviation(1.005, 1.000)
	if deviation < 0 {
		t.Logf("Negative deviation: %.6f (cheap is overpriced)", deviation)
	}

	// Test exact peg
	deviation = engine.EvaluatePegDeviation(1.000, 1.000)
	if deviation == 0 {
		t.Logf("Zero deviation: %.6f (pegged)", deviation)
	}
}

func TestShouldOpenStablecoinPosition(t *testing.T) {
	cfg := StablecoinConfig{
		EntryThreshold:      0.003,  // 0.3%
		ExitThreshold:       0.0005, // 0.05%
		MaxPositions:        5,
		NotionalPerSideUSDT: 1000,
		MaxAdds:             3,
		Symbols:             []string{"USDC"},
	}
	engine := NewStablecoinEngine(cfg, nil)

	// Deviation below threshold: should NOT open
	if engine.ShouldOpenStablecoinPosition(0.002) {
		t.Fatal("Should not open at 0.2% deviation (threshold 0.3%)")
	}

	// Deviation at threshold: should open
	if !engine.ShouldOpenStablecoinPosition(0.003) {
		t.Fatal("Should open at 0.3% deviation (threshold 0.3%)")
	}

	// Deviation above threshold: should open
	if !engine.ShouldOpenStablecoinPosition(0.005) {
		t.Fatal("Should open at 0.5% deviation (threshold 0.3%)")
	}
}

func TestShouldCloseStablecoinPosition(t *testing.T) {
	cfg := StablecoinConfig{
		EntryThreshold:      0.003,
		ExitThreshold:       0.0005,  // 0.05%
		MaxPositions:        5,
		NotionalPerSideUSDT: 1000,
		MaxAdds:             3,
		Symbols:             []string{"USDC"},
	}
	engine := NewStablecoinEngine(cfg, nil)

	// Deviation above exit threshold: should NOT close
	if engine.ShouldCloseStablecoinPosition(0.001) {
		t.Fatal("Should not close at 0.1% deviation (exit threshold 0.05%)")
	}

	// Deviation at exit threshold: should close
	if !engine.ShouldCloseStablecoinPosition(0.0005) {
		t.Fatal("Should close at 0.05% deviation (exit threshold 0.05%)")
	}

	// Deviation below exit threshold: should close
	if !engine.ShouldCloseStablecoinPosition(0.00001) {
		t.Fatal("Should close at 0.001% deviation (exit threshold 0.05%)")
	}
}

func TestStablecoinOpenPositionDryRun(t *testing.T) {
	cfg := StablecoinConfig{
		EntryThreshold:      0.003,
		ExitThreshold:       0.0005,
		MaxPositions:        5,
		NotionalPerSideUSDT: 1000,
		MaxAdds:             3,
		Symbols:             []string{"USDC"},
	}
	// Dry-run mode: trader is nil
	engine := NewStablecoinEngine(cfg, nil)

	// In dry-run, OpenPosition should return an error but log the intended action
	pos, err := engine.OpenPosition("USDC", "Bybit", "BingX", 0.995, 1.000)
	if err == nil {
		t.Fatal("Expected error in dry-run mode")
	}
	if pos != nil {
		t.Fatal("Expected nil position in dry-run mode")
	}
	t.Logf("Dry-run error (expected): %v", err)
}

func TestStablecoinOpenPositionLiveMode(t *testing.T) {
	cfg := StablecoinConfig{
		EntryThreshold:      0.003,
		ExitThreshold:       0.0005,
		MaxPositions:        5,
		NotionalPerSideUSDT: 1000,
		MaxAdds:             3,
		Symbols:             []string{"USDC"},
	}
	mockTrader := &MockTraderForStablecoin{}
	engine := NewStablecoinEngine(cfg, mockTrader)

	pos, err := engine.OpenPosition("USDC", "Bybit", "BingX", 0.995, 1.000)
	if err != nil {
		t.Fatalf("Failed to open position: %v", err)
	}
	if pos == nil {
		t.Fatal("Expected non-nil position")
	}

	// Verify position values
	if pos.Symbol != "USDC" {
		t.Errorf("Expected symbol USDC, got %s", pos.Symbol)
	}
	if pos.LongExchange != "Bybit" {
		t.Errorf("Expected long exchange Bybit, got %s", pos.LongExchange)
	}
	if pos.ShortExchange != "BingX" {
		t.Errorf("Expected short exchange BingX, got %s", pos.ShortExchange)
	}
	if pos.EntryLongPx != 0.995 {
		t.Errorf("Expected entry long price 0.995, got %.6f", pos.EntryLongPx)
	}
	if pos.EntryShortPx != 1.000 {
		t.Errorf("Expected entry short price 1.000, got %.6f", pos.EntryShortPx)
	}

	// Verify that the position is stored in the engine
	positions := engine.GetPositions()
	if len(positions) != 1 {
		t.Errorf("Expected 1 position, got %d", len(positions))
	}
	if _, exists := positions["USDC"]; !exists {
		t.Fatal("USDC position not found in engine")
	}

	t.Logf("Position opened: %+v", pos)
}

func TestStablecoinMonitorUpdateAndGetPrice(t *testing.T) {
	monitor := NewStablecoinMonitor([]string{"USDC", "USDT"}, 0.002)

	monitor.UpdatePrice("USDC", "Bybit", 0.9995)
	monitor.UpdatePrice("USDC", "BingX", 1.0005)

	price, err := monitor.GetPrice("USDC", "Bybit")
	if err != nil {
		t.Fatalf("Failed to get Bybit USDC price: %v", err)
	}
	if price != 0.9995 {
		t.Errorf("Expected price 0.9995, got %.6f", price)
	}

	price, err = monitor.GetPrice("USDC", "BingX")
	if err != nil {
		t.Fatalf("Failed to get BingX USDC price: %v", err)
	}
	if price != 1.0005 {
		t.Errorf("Expected price 1.0005, got %.6f", price)
	}

	t.Log("Price retrieval test passed")
}

func TestStablecoinMonitorScanForOpportunities(t *testing.T) {
	monitor := NewStablecoinMonitor([]string{"USDC"}, 0.002)

	// Set up prices with a 0.3% deviation
	monitor.UpdatePrice("USDC", "Bybit", 0.9970)
	monitor.UpdatePrice("USDC", "BingX", 1.0030)

	opportunities := monitor.ScanForOpportunities([]string{"Bybit", "BingX"}, 0.003)
	if len(opportunities) != 1 {
		t.Errorf("Expected 1 opportunity, got %d", len(opportunities))
	}

	if len(opportunities) > 0 {
		opp := opportunities[0]
		if opp.Symbol != "USDC" {
			t.Errorf("Expected symbol USDC, got %s", opp.Symbol)
		}
		if opp.CheapExch != "Bybit" {
			t.Errorf("Expected cheap exchange Bybit, got %s", opp.CheapExch)
		}
		if opp.ExpensiveExch != "BingX" {
			t.Errorf("Expected expensive exchange BingX, got %s", opp.ExpensiveExch)
		}

		deviationPct := opp.DeviationPct * 100
		t.Logf("Opportunity: %s %.4f%% deviation (%.6f on %s vs %.6f on %s)",
			opp.Symbol, deviationPct, opp.CheapPrice, opp.CheapExch, opp.ExpensivePrice, opp.ExpensiveExch)
	}
}
