// internal/strategy/price_monitor_test.go
package strategy

import (
	"testing"
	"time"
)

func TestStablecoinMonitorNewMonitor(t *testing.T) {
	symbols := []string{"USDC", "USDT", "BUSD"}
	monitor := NewStablecoinMonitor(symbols, 0.002)

	if monitor == nil {
		t.Fatal("Expected non-nil monitor")
	}

	// Verify that prices map is initialized for each symbol
	for _, sym := range symbols {
		// Try updating a price to verify the symbol exists
		monitor.UpdatePrice(sym, "test", 1.0)
		price, err := monitor.GetPrice(sym, "test")
		if err != nil {
			t.Errorf("Failed to get price for %s: %v", sym, err)
		}
		if price != 1.0 {
			t.Errorf("Expected price 1.0 for %s, got %.6f", sym, price)
		}
	}
}

func TestStablecoinMonitorGetSpread(t *testing.T) {
	monitor := NewStablecoinMonitor([]string{"USDC"}, 0.002)

	monitor.UpdatePrice("USDC", "Bybit", 0.9950)
	monitor.UpdatePrice("USDC", "BingX", 1.0050)

	spread, err := monitor.GetSpread("USDC", "Bybit", "BingX")
	if err != nil {
		t.Fatalf("Failed to get spread: %v", err)
	}

	// Spread should be negative because Bybit is cheaper
	// spread = (0.9950 - 1.0050) / 1.0050 = -0.00995... ≈ -0.01 (negative = long exchange is cheaper)
	if spread >= 0 {
		t.Errorf("Expected negative spread (cheap < expensive), got %.6f", spread)
	}

	expectedSpread := (0.9950 - 1.0050) / 1.0050
	if spread < expectedSpread-0.0001 || spread > expectedSpread+0.0001 {
		t.Errorf("Expected spread around %.6f, got %.6f", expectedSpread, spread)
	}

	t.Logf("Spread between Bybit (%.6f) and BingX (%.6f): %.6f%%", 0.9950, 1.0050, spread*100)
}

func TestStablecoinMonitorIsStale(t *testing.T) {
	monitor := NewStablecoinMonitor([]string{"USDC"}, 0.002)

	// Price doesn't exist yet: should be stale
	if !monitor.IsStale("USDC", "Bybit", time.Minute) {
		t.Fatal("Expected stale for non-existent price")
	}

	// Update price: should not be stale immediately
	monitor.UpdatePrice("USDC", "Bybit", 1.0)
	if monitor.IsStale("USDC", "Bybit", time.Minute) {
		t.Fatal("Expected fresh price immediately after update")
	}

	// With a very short timeout, it should be stale
	time.Sleep(10 * time.Millisecond)
	if !monitor.IsStale("USDC", "Bybit", time.Millisecond) {
		t.Fatal("Expected stale with 1ms timeout after 10ms elapsed")
	}
}

func TestStablecoinMonitorGetLatestSnapshot(t *testing.T) {
	monitor := NewStablecoinMonitor([]string{"USDC"}, 0.002)

	// No snapshot exists yet
	snapshot := monitor.GetLatestSnapshot("USDC", "Bybit")
	if snapshot != nil {
		t.Fatal("Expected nil snapshot for non-existent price")
	}

	// Add a price and retrieve snapshot
	monitor.UpdatePrice("USDC", "Bybit", 0.9995)
	snapshot = monitor.GetLatestSnapshot("USDC", "Bybit")
	if snapshot == nil {
		t.Fatal("Expected non-nil snapshot after update")
	}
	if snapshot.Symbol != "USDC" {
		t.Errorf("Expected symbol USDC, got %s", snapshot.Symbol)
	}
	if snapshot.Exchange != "Bybit" {
		t.Errorf("Expected exchange Bybit, got %s", snapshot.Exchange)
	}
	if snapshot.Price != 0.9995 {
		t.Errorf("Expected price 0.9995, got %.6f", snapshot.Price)
	}

	t.Logf("Snapshot retrieved: %+v", snapshot)
}

func TestDeviationOpportunityMultipleExchanges(t *testing.T) {
	monitor := NewStablecoinMonitor([]string{"USDC", "USDT"}, 0.001)

	// Set up prices for USDC across 3 exchanges
	// Bybit: 0.998
	// BingX: 1.002
	// Hyperliquid: 0.999
	monitor.UpdatePrice("USDC", "Bybit", 0.9980)
	monitor.UpdatePrice("USDC", "BingX", 1.0020)
	monitor.UpdatePrice("USDC", "Hyperliquid", 0.9990)

	opportunities := monitor.ScanForOpportunities([]string{"Bybit", "BingX", "Hyperliquid"}, 0.002)

	// Should find at least one opportunity (Bybit-BingX spread is large)
	if len(opportunities) == 0 {
		t.Fatal("Expected at least one opportunity")
	}

	t.Logf("Found %d opportunities:", len(opportunities))
	for _, opp := range opportunities {
		deviationPct := opp.DeviationPct * 100
		t.Logf("  %s: %.4f%% (long at %.6f on %s, short at %.6f on %s)",
			opp.Symbol, deviationPct, opp.CheapPrice, opp.CheapExch, opp.ExpensivePrice, opp.ExpensiveExch)
	}
}

func TestStablecoinMonitorNoPriceDataReturnsError(t *testing.T) {
	monitor := NewStablecoinMonitor([]string{"USDC"}, 0.002)

	// Try to get price without setting it first
	_, err := monitor.GetPrice("USDC", "NonExistent")
	if err == nil {
		t.Fatal("Expected error when price data doesn't exist")
	}

	t.Logf("Expected error: %v", err)
}

func TestStablecoinMonitorMultipleSymbols(t *testing.T) {
	monitor := NewStablecoinMonitor([]string{"USDC", "USDT", "BUSD"}, 0.002)

	// Update prices for multiple stablecoins
	prices := map[string]map[string]float64{
		"USDC": {
			"Bybit": 0.9990,
			"BingX": 1.0010,
		},
		"USDT": {
			"Bybit": 0.9985,
			"BingX": 1.0015,
		},
		"BUSD": {
			"Bybit": 1.0000,
			"BingX": 1.0000,
		},
	}

	for symbol, exchanges := range prices {
		for exchange, price := range exchanges {
			monitor.UpdatePrice(symbol, exchange, price)
		}
	}

	// Scan for opportunities
	opportunities := monitor.ScanForOpportunities([]string{"Bybit", "BingX"}, 0.001)

	// Should find 2 opportunities (USDC and USDT have > 0.1% deviation, BUSD is pegged)
	if len(opportunities) < 2 {
		t.Errorf("Expected at least 2 opportunities, got %d", len(opportunities))
	}

	t.Logf("Found %d opportunities across multiple stablecoins", len(opportunities))
}
