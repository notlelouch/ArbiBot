// internal/strategy/meme_volatility_test.go
package strategy

import (
	"testing"
	"time"
)

// MockTraderForMeme mocks the Trader interface for meme trading
type MockTraderForMeme struct {
	openLongQty   float64
	openShortQty  float64
	closeLongQty  float64
	closeShortQty float64
}

func (m *MockTraderForMeme) SetLeverage(exchange, symbol string) error {
	return nil
}

func (m *MockTraderForMeme) NormalizeQty(exchange, symbol string, qty float64) (float64, error) {
	return qty, nil
}

func (m *MockTraderForMeme) OpenLong(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error) {
	m.openLongQty = qty
	return qty, "meme-long-1", nil
}

func (m *MockTraderForMeme) OpenShort(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error) {
	m.openShortQty = qty
	return qty, "meme-short-1", nil
}

func (m *MockTraderForMeme) CloseLong(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error) {
	m.closeLongQty = qty
	return qty, "meme-close-long-1", nil
}

func (m *MockTraderForMeme) CloseShort(exchange, symbol string, qty, price float64) (filledQty float64, orderID string, err error) {
	m.closeShortQty = qty
	return qty, "meme-close-short-1", nil
}

func TestMemeVolatilityEngineInitialization(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,    // 1% divergence
		ExitThreshold:         0.1,    // 0.1% convergence
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0, // 2% stop-loss
		Symbols:               []string{"SHIB", "DOGE", "FLOKI"},
	}

	engine := NewMemeVolatilityEngine(cfg, nil)
	if engine == nil {
		t.Fatal("Expected non-nil engine")
	}

	positions := engine.GetPositions()
	if len(positions) != 0 {
		t.Errorf("Expected 0 initial positions, got %d", len(positions))
	}

	if engine.GetTotalRealizedPnL() != 0 {
		t.Errorf("Expected 0 initial PnL, got %.2f", engine.GetTotalRealizedPnL())
	}

	t.Log("Meme volatility engine initialized successfully")
}

func TestUpdatePriceHistory(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,
		ExitThreshold:         0.1,
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0,
		Symbols:               []string{"SHIB"},
	}
	engine := NewMemeVolatilityEngine(cfg, nil)

	// Add multiple price points
	prices := []float64{0.0000100, 0.0000102, 0.0000105, 0.0000103, 0.0000101}
	for _, price := range prices {
		engine.UpdatePriceHistory("SHIB", "Bybit", price)
	}

	snapshot := engine.GetVolatilitySnapshot("SHIB")
	if snapshot == nil {
		t.Fatal("Expected non-nil snapshot")
	}

	if snapshot.CurrentPrice != prices[len(prices)-1] {
		t.Errorf("Expected current price %.8f, got %.8f", prices[len(prices)-1], snapshot.CurrentPrice)
	}

	// Volatility should be > 0 after multiple price points
	if snapshot.Volatility <= 0 {
		t.Errorf("Expected positive volatility, got %.8f", snapshot.Volatility)
	}

	t.Logf("Price history: %v, Volatility: %.8f", prices, snapshot.Volatility)
}

func TestIsHighVolatility(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,
		ExitThreshold:         0.1,
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0,
		Symbols:               []string{"DOGE"},
	}
	engine := NewMemeVolatilityEngine(cfg, nil)

	// Add volatile price history (large swings)
	volatilePrices := []float64{1.00, 1.05, 0.95, 1.10, 0.90, 1.08}
	for _, price := range volatilePrices {
		engine.UpdatePriceHistory("DOGE", "Bybit", price)
	}

	volatility, isHigh := engine.IsHighVolatility("DOGE")
	if !isHigh {
		t.Logf("Volatility: %.2f%% - may not be considered high", volatility*100)
	}

	t.Logf("DOGE volatility: %.4f, high=%v", volatility, isHigh)
}

func TestRecordDivergence(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,
		ExitThreshold:         0.1,
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0,
		Symbols:               []string{"FLOKI"},
	}
	engine := NewMemeVolatilityEngine(cfg, nil)

	// Record divergence
	engine.RecordDivergence("FLOKI", 0.015) // 1.5%
	snapshot := engine.GetVolatilitySnapshot("FLOKI")
	if snapshot == nil {
		t.Fatal("Expected non-nil snapshot")
	}
	if snapshot.RecentDivergence != 0.015 {
		t.Errorf("Expected divergence 0.015, got %.6f", snapshot.RecentDivergence)
	}

	// Record larger divergence
	engine.RecordDivergence("FLOKI", 0.025) // 2.5%
	snapshot = engine.GetVolatilitySnapshot("FLOKI")
	if snapshot.RecentDivergence != 0.025 {
		t.Errorf("Expected divergence 0.025, got %.6f", snapshot.RecentDivergence)
	}

	t.Logf("Recorded divergence: %.4f%%", snapshot.RecentDivergence*100)
}

func TestShouldOpenMemePosition(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0, // 1%
		ExitThreshold:         0.1,
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0,
		Symbols:               []string{"SHIB"},
	}
	engine := NewMemeVolatilityEngine(cfg, nil)

	// Below threshold: should not open
	if engine.ShouldOpenMemePosition(0.008, 0.015) {
		t.Fatal("Should not open at 0.8% divergence (threshold 1%)")
	}

	// At threshold with volatility: should open
	if !engine.ShouldOpenMemePosition(0.010, 0.025) {
		t.Fatal("Should open at 1% divergence with 2.5% volatility")
	}

	// Above threshold but no volatility: should not open
	if engine.ShouldOpenMemePosition(0.015, 0.005) {
		t.Fatal("Should not open without volatility even if divergence is high")
	}

	t.Log("Entry threshold logic verified")
}

func TestShouldCloseMemePositionConvergence(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,
		ExitThreshold:         0.1,  // 0.1%
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0,
		Symbols:               []string{"DOGE"},
	}
	engine := NewMemeVolatilityEngine(cfg, nil)

	pos := &MemePosition{
		Symbol:        "DOGE",
		EntrySpread:   0.015,
		EntryTime:     time.Now(),
		HighestProfitSpread: 0.015,
		LowestProfitSpread:  0.015,
	}

	// Spread still wide: no close
	reason := engine.ShouldCloseMemePosition("DOGE", 0.012, pos)
	if reason != "" {
		t.Errorf("Expected no close at 0.12%% spread, got reason: %s", reason)
	}

	// Spread converged: close
	reason = engine.ShouldCloseMemePosition("DOGE", 0.005, pos)
	if reason != "converged" {
		t.Errorf("Expected 'converged', got: %s", reason)
	}

	t.Log("Convergence exit logic verified")
}

func TestShouldCloseMemePositionStopLoss(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,
		ExitThreshold:         0.1,
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0, // 2% max loss
		Symbols:               []string{"SHIB"},
	}
	engine := NewMemeVolatilityEngine(cfg, nil)

	pos := &MemePosition{
		Symbol:        "SHIB",
		EntrySpread:   0.015,   // Entered at 1.5% spread
		EntryTime:     time.Now(),
		HighestProfitSpread: 0.015,
		LowestProfitSpread:  0.015,
	}

	// Spread within stop-loss: no close
	reason := engine.ShouldCloseMemePosition("SHIB", 0.020, pos) // spread widened to 2%, loss = 0.5%
	if reason != "" {
		t.Errorf("Expected no close within stop-loss, got reason: %s", reason)
	}

	// Spread exceeded stop-loss: close
	reason = engine.ShouldCloseMemePosition("SHIB", -0.005, pos) // spread reversed to -0.5%, loss = 2%
	if reason != "stop-loss" {
		t.Errorf("Expected 'stop-loss', got: %s", reason)
	}

	t.Log("Stop-loss exit logic verified")
}

func TestShouldCloseMemePositionTimeout(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,
		ExitThreshold:         0.1,
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 1 * time.Second, // Very short hold time for testing
		StopLossPercent:       2.0,
		Symbols:               []string{"FLOKI"},
	}
	engine := NewMemeVolatilityEngine(cfg, nil)

	pos := &MemePosition{
		Symbol:        "FLOKI",
		EntrySpread:   0.015,
		EntryTime:     time.Now().Add(-2 * time.Second), // 2 seconds ago
		HighestProfitSpread: 0.015,
		LowestProfitSpread:  0.015,
	}

	// Position timed out
	reason := engine.ShouldCloseMemePosition("FLOKI", 0.020, pos)
	if reason != "timeout" {
		t.Errorf("Expected 'timeout', got: %s", reason)
	}

	t.Log("Timeout exit logic verified")
}

func TestOpenMemePositionDryRun(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,
		ExitThreshold:         0.1,
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0,
		Symbols:               []string{"DOGE"},
	}
	// Dry-run mode: trader is nil
	engine := NewMemeVolatilityEngine(cfg, nil)

	pos, err := engine.OpenPosition("DOGE", "Bybit", "BingX", 1.00, 1.010, 0.03)
	if err == nil {
		t.Fatal("Expected error in dry-run mode")
	}
	if pos != nil {
		t.Fatal("Expected nil position in dry-run mode")
	}

	t.Logf("Dry-run error (expected): %v", err)
}

func TestOpenMemePositionLiveMode(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,
		ExitThreshold:         0.1,
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0,
		Symbols:               []string{"SHIB"},
	}
	mockTrader := &MockTraderForMeme{}
	engine := NewMemeVolatilityEngine(cfg, mockTrader)

	pos, err := engine.OpenPosition("SHIB", "Bybit", "BingX", 0.00001000, 0.00001010, 0.035)
	if err != nil {
		t.Fatalf("Failed to open position: %v", err)
	}
	if pos == nil {
		t.Fatal("Expected non-nil position")
	}

	if pos.Symbol != "SHIB" {
		t.Errorf("Expected symbol SHIB, got %s", pos.Symbol)
	}

	// Verify position is stored
	positions := engine.GetPositions()
	if len(positions) != 1 {
		t.Errorf("Expected 1 position, got %d", len(positions))
	}

	t.Logf("Position opened: %+v", pos)
}

func TestCloseMemePositionAndPnL(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,
		ExitThreshold:         0.1,
		MaxPositions:          3,
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0,
		Symbols:               []string{"DOGE"},
	}
	mockTrader := &MockTraderForMeme{}
	engine := NewMemeVolatilityEngine(cfg, mockTrader)

	// Open position
	pos, err := engine.OpenPosition("DOGE", "Bybit", "BingX", 1.0000, 1.0100, 0.03)
	if err != nil {
		t.Fatalf("Failed to open position: %v", err)
	}

	// Verify position is open
	positions := engine.GetPositions()
	if len(positions) != 1 {
		t.Fatalf("Expected 1 open position, got %d", len(positions))
	}

	// Close position with profit
	closeErr := engine.ClosePosition("DOGE", 1.0000, 1.0050, "converged")
	if closeErr != nil {
		t.Fatalf("Failed to close position: %v", closeErr)
	}

	// Verify position is closed
	positions = engine.GetPositions()
	if len(positions) != 0 {
		t.Errorf("Expected 0 open positions after close, got %d", len(positions))
	}

	// Verify PnL is recorded
	pnl := engine.GetTotalRealizedPnL()
	if pnl <= 0 {
		t.Errorf("Expected positive PnL, got %.4f", pnl)
	}

	tradeCount := engine.GetClosedTradeCount()
	if tradeCount != 1 {
		t.Errorf("Expected 1 closed trade, got %d", tradeCount)
	}

	t.Logf("Position closed with PnL=%.4f (total trades=%d)", pnl, tradeCount)
}

func TestMaxPositionsConstraint(t *testing.T) {
	cfg := MemeVolatilityConfig{
		EntryThreshold:        1.0,
		ExitThreshold:         0.1,
		MaxPositions:          2, // Only 2 concurrent
		NotionalPerSideUSDT:   500,
		MaxAdds:               2,
		MaxVolatilityHoldTime: 5 * time.Minute,
		StopLossPercent:       2.0,
		Symbols:               []string{"SHIB", "DOGE", "FLOKI"},
	}
	mockTrader := &MockTraderForMeme{}
	engine := NewMemeVolatilityEngine(cfg, mockTrader)

	// Open first position
	_, err1 := engine.OpenPosition("SHIB", "Bybit", "BingX", 0.00001000, 0.00001010, 0.03)
	if err1 != nil {
		t.Fatalf("Failed to open first position: %v", err1)
	}

	// Open second position
	_, err2 := engine.OpenPosition("DOGE", "Bybit", "BingX", 1.0000, 1.0100, 0.03)
	if err2 != nil {
		t.Fatalf("Failed to open second position: %v", err2)
	}

	// Try to open third position (should fail)
	_, err3 := engine.OpenPosition("FLOKI", "Bybit", "BingX", 1.5000, 1.5150, 0.03)
	if err3 == nil {
		t.Fatal("Expected error when opening position beyond max limit")
	}

	t.Logf("Max positions constraint verified: %v", err3)
}
