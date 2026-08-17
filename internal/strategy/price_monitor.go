// internal/strategy/price_monitor.go
package strategy

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// PriceSnapshot holds the latest price for a symbol on an exchange
type PriceSnapshot struct {
	Symbol    string
	Exchange  string
	Price     float64
	Timestamp time.Time
}

// StablecoinMonitor tracks stablecoin prices across multiple exchanges
// and detects peg deviations for arbitrage opportunities
type StablecoinMonitor struct {
	mu                 sync.RWMutex
	prices             map[string]map[string]*PriceSnapshot // [symbol][exchange] => price
	stablecoins        []string
	minDeviationNotify float64 // log significant deviations above this threshold
}

// NewStablecoinMonitor creates a monitor for specified stablecoins
func NewStablecoinMonitor(stablecoins []string, minDeviationNotify float64) *StablecoinMonitor {
	sm := &StablecoinMonitor{
		prices:             make(map[string]map[string]*PriceSnapshot),
		stablecoins:        stablecoins,
		minDeviationNotify: minDeviationNotify,
	}

	for _, sc := range stablecoins {
		sm.prices[sc] = make(map[string]*PriceSnapshot)
	}

	return sm
}

// UpdatePrice records a new price snapshot for a stablecoin on an exchange
func (sm *StablecoinMonitor) UpdatePrice(symbol, exchange string, price float64) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	if _, exists := sm.prices[symbol]; !exists {
		sm.prices[symbol] = make(map[string]*PriceSnapshot)
	}

	sm.prices[symbol][exchange] = &PriceSnapshot{
		Symbol:    symbol,
		Exchange:  exchange,
		Price:     price,
		Timestamp: time.Now(),
	}
}

// GetPrice returns the latest price for a symbol on a specific exchange
func (sm *StablecoinMonitor) GetPrice(symbol, exchange string) (float64, error) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	if exchangePrices, exists := sm.prices[symbol]; exists {
		if snapshot, exists := exchangePrices[exchange]; exists {
			// Warn if data is stale (>1 minute old)
			if time.Since(snapshot.Timestamp) > time.Minute {
				log.Printf("[WARNING] Stablecoin %s price on %s is %.1f seconds old", symbol, exchange, time.Since(snapshot.Timestamp).Seconds())
			}
			return snapshot.Price, nil
		}
	}

	return 0, fmt.Errorf("no price data for %s on %s", symbol, exchange)
}

// GetSpread returns the price spread between two exchanges for a stablecoin
func (sm *StablecoinMonitor) GetSpread(symbol, exchLong, exchShort string) (float64, error) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	if exchangePrices, exists := sm.prices[symbol]; exists {
		longSnap, longExists := exchangePrices[exchLong]
		shortSnap, shortExists := exchangePrices[exchShort]

		if !longExists || !shortExists {
			return 0, fmt.Errorf("missing price data for %s: long=%v short=%v", symbol, longExists, shortExists)
		}

		// Spread = (long_price - short_price) / short_price
		// Positive = long is underpriced (good arb opportunity)
		return (longSnap.Price - shortSnap.Price) / shortSnap.Price, nil
	}

	return 0, fmt.Errorf("no price data for stablecoin %s", symbol)
}

// DeviationOpportunity represents a stablecoin peg deviation arbitrage opportunity
type DeviationOpportunity struct {
	Symbol         string
	CheapExch      string
	ExpensiveExch  string
	CheapPrice     float64
	ExpensivePrice float64
	DeviationPct   float64 // positive = opportunity exists
}

// ScanForOpportunities scans all monitored stablecoins for arbitrage opportunities
func (sm *StablecoinMonitor) ScanForOpportunities(exchanges []string, minDeviation float64) []DeviationOpportunity {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	var opportunities []DeviationOpportunity

	for symbol := range sm.prices {
		// Find all pairs of exchanges
		validPrices := make(map[string]float64)
		for _, exch := range exchanges {
			if snap, exists := sm.prices[symbol][exch]; exists && time.Since(snap.Timestamp) < 2*time.Minute {
				validPrices[exch] = snap.Price
			}
		}

		// Need at least 2 exchanges with prices
		if len(validPrices) < 2 {
			continue
		}

		// Check all pairs
		exchList := make([]string, 0, len(validPrices))
		for e := range validPrices {
			exchList = append(exchList, e)
		}

		for i := 0; i < len(exchList); i++ {
			for j := i + 1; j < len(exchList); j++ {
				e1, e2 := exchList[i], exchList[j]
				p1, p2 := validPrices[e1], validPrices[e2]

				var cheapExch, expensiveExch string
				var cheapPrice, expensivePrice float64
				var deviation float64

				if p1 < p2 {
					cheapExch, expensiveExch = e1, e2
					cheapPrice, expensivePrice = p1, p2
					deviation = (p2 - p1) / p1
				} else {
					cheapExch, expensiveExch = e2, e1
					cheapPrice, expensivePrice = p1, p2
					deviation = (p1 - p2) / p2
				}

				if deviation >= minDeviation {
					opportunities = append(opportunities, DeviationOpportunity{
						Symbol:         symbol,
						CheapExch:      cheapExch,
						ExpensiveExch:  expensiveExch,
						CheapPrice:     cheapPrice,
						ExpensivePrice: expensivePrice,
						DeviationPct:   deviation,
					})

					if deviation >= sm.minDeviationNotify {
						log.Printf("[STABLECOIN OPP] %s: %.6f (%s) vs %.6f (%s) = %.4f%% deviation",
							symbol, cheapPrice, cheapExch, expensivePrice, expensiveExch, deviation*100)
					}
				}
			}
		}
	}

	return opportunities
}

// GetLatestSnapshot returns the most recent price snapshot for a symbol on an exchange
func (sm *StablecoinMonitor) GetLatestSnapshot(symbol, exchange string) *PriceSnapshot {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	if exchangePrices, exists := sm.prices[symbol]; exists {
		if snapshot, exists := exchangePrices[exchange]; exists {
			return snapshot
		}
	}

	return nil
}

// IsStale checks if price data for a symbol on an exchange is older than maxAge
func (sm *StablecoinMonitor) IsStale(symbol, exchange string, maxAge time.Duration) bool {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	if exchangePrices, exists := sm.prices[symbol]; exists {
		if snapshot, exists := exchangePrices[exchange]; exists {
			return time.Since(snapshot.Timestamp) > maxAge
		}
	}

	return true
}
