# Meme Coins & New Listings - Volatility-Based Arbitrage (DRY-RUN)

## Overview

This document describes the **Meme Coins & New Listings** volatility-based arbitrage strategy, which detects and arbitrages high-volatility assets (meme coins, newly listed tokens) across exchanges.

## Strategy Concept

### How It Works

1. **High-Volatility Detection**: Monitors meme coins (SHIB, DOGE, FLOKI, PEPE, WIF, MEME, BONK) for price volatility spikes
2. **Divergence Opportunity**: Identifies when price divergence exceeds 1% between exchanges
3. **Volatility Confirmation**: Only trades when both divergence AND volatility conditions are met
4. **Position Entry**: Opens long/short pairs at large spreads (1-2% vs 0.5% for regular arbs)
5. **Smart Exit**: Closes on convergence, stop-loss (3%), or timeout (10 minutes)

### Why Meme Coins?

Meme coins are ideal for volatility-based arbitrage:
- **Extreme Volatility**: Price swings of 5-20% within hours
- **Thin Order Books**: Creates large divergences between exchanges
- **Mean Reversion**: Violent swings tend to revert back quickly
- **Low Correlation**: Independent from Bitcoin/Ethereum
- **High Frequency**: Many volatility spikes per day

### Risk/Reward Profile

| Metric | Value |
|--------|-------|
| Entry Threshold | 1% divergence (vs 0.5% for regular arb) |
| Exit Threshold | 0.1% convergence (tight exit) |
| Stop-Loss | 3% max loss per position |
| Max Hold Time | 10 minutes (force-close if not converged) |
| Position Size | $250 per leg (smaller than regular arbs) |
| Leverage | 1x base (2-5x allowed on meme coins) |
| Risk Level | **HIGH** (meme coin inherent risk) |

## Implementation Status: DRY-RUN MODE

**⚠️ IMPORTANT**: This strategy currently runs in **DRY-RUN MODE ONLY**
- No real orders are placed
- All trades are simulated
- Logs show what would be traded
- Simulated PnL is calculated
- Ready for live testing when approved

### Why DRY-Run Only?

1. Meme coins carry higher risk than regular arbitrage
2. Needs validation with real market conditions
3. Allows testing of entry/exit logic
4. Measures realistic slippage and fill rates
5. Safety mechanism before deploying real capital

## Configuration

### Default Settings (in main.go)

```go
memeCfg := strategy.MemeVolatilityConfig{
    EntryThreshold:        0.01,            // 1% divergence
    ExitThreshold:         0.001,           // 0.1% convergence
    MaxPositions:          3,               // Max 3 concurrent
    NotionalPerSideUSDT:   250,             // $250 per leg
    MaxAdds:               2,               // Conservative averaging
    MaxVolatilityHoldTime: 10 * time.Minute, // Force-close after 10 min
    StopLossPercent:       3.0,             // 3% stop-loss
    Symbols:               []string{"SHIB", "DOGE", "FLOKI", "PEPE", "WIF", "MEME", "BONK"},
}
```

### To Modify Settings

Edit `memeCfg` in [cmd/arbibot/main.go] around line 68:

```go
memeCfg := strategy.MemeVolatilityConfig{
    EntryThreshold:        0.01,    // Lower = more trades, higher = fewer but more profitable
    ExitThreshold:         0.001,   // Lower = tighter exits, higher = capture larger moves
    MaxPositions:          3,       // Adjust concurrent limit
    NotionalPerSideUSDT:   250,     // Size per position (start small!)
    MaxAdds:               2,       // Reduce to 1 for safer trading
    MaxVolatilityHoldTime: 10 * time.Minute, // Shorter = more frequent exits
    StopLossPercent:       3.0,     // Tighter stop-loss for risk mgmt
    Symbols:               []string{"SHIB", "DOGE", "FLOKI", "PEPE", "WIF", "MEME", "BONK"},
}
```

## Components

### 1. MemeVolatilityEngine [internal/strategy/meme_volatility.go]

Core engine managing volatility-based positions:

```go
type MemeVolatilityEngine struct {
    positions         map[string]*MemePosition
    volatilityData    map[string]*VolatilitySnapshot
    config            MemeVolatilityConfig
    trader            Trader
    totalRealizedPnL  float64
    closedTradeCount  int
}
```

**Key Methods**:
- `UpdatePriceHistory()` - Record price point, calculate rolling volatility
- `RecordDivergence()` - Track largest divergence between exchanges
- `IsHighVolatility()` - Check if volatility exceeds threshold
- `ShouldOpenMemePosition()` - Entry logic (divergence + volatility)
- `ShouldCloseMemePosition()` - Exit logic (convergence, stop-loss, timeout)
- `OpenPosition()` - Place simulated long/short orders
- `ClosePosition()` - Close position and calculate PnL
- `GetPositions()`, `GetTotalRealizedPnL()` - Status queries

### 2. VolatilitySnapshot

Tracks price volatility for a symbol:

```go
type VolatilitySnapshot struct {
    Symbol           string
    Exchange         string
    CurrentPrice     float64
    HighPrice        float64 // within lookback window
    LowPrice         float64 // within lookback window
    Volatility       float64 // standard deviation (normalized)
    RecentDivergence float64 // largest recent divergence %
    PriceHistory     []float64 // last 100 prices
    LastUpdate       time.Time
}
```

### 3. MemePosition

Tracks individual meme volatility positions:

```go
type MemePosition struct {
    Symbol            string
    LongExchange      string
    ShortExchange     string
    EntryLongPx       float64
    EntryShortPx      float64
    Qty               float64
    Notional          float64
    EntrySpread       float64 // divergence % at entry
    EntryTime         time.Time
    AddCount          int
    LastAddSpread     float64
    HighestProfitSpread float64 // track best point
    LowestProfitSpread  float64 // track worst point
}
```

## Monitoring & Logging

### Log Output Examples

**Initialization**:
```
[INFO] Meme coin volatility engine ready (DRY-RUN): symbols=[SHIB DOGE FLOKI PEPE WIF MEME BONK], entryThreshold=1%, maxHold=10min
```

**Opportunity Detected**:
```
[MEME-VOL] Opportunity: SHIB at 1.24% divergence (volatility=3.45%)
```

**Simulated Trade Opened** (DRY-RUN):
```
[DRY-RUN] Meme SHIB: would open LONG on Bybit @ 0.00001000 / SHORT on BingX @ 0.00001010 (spread=1.00%, vol=3.45%)
```

**Position Closed**:
```
[MEME-VOL] Closed SHIB: converged (spread=0.08%, hold=45s, reason=converged, cumulative PnL=2.50, trades=3)
```

**Status Report** (every 10 seconds):
```
[MEME-VOL] DRY-RUN: Active positions: 2, Simulated PnL: 7.50 USDT, Closed Trades: 3
  SHIB: 2500.0000 units, entry spread=1.12%, hold time=23s
  DOGE: 500.0000 units, entry spread=1.05%, hold time=67s
```

### Key Metrics to Monitor

1. **Volatility Score** - Normalized standard deviation (higher = more volatility)
2. **Divergence %** - Price difference between exchanges
3. **Hold Time** - How long position was open
4. **PnL per Trade** - Profit/loss on each closed position
5. **Win Rate** - % of profitable trades
6. **Max Drawdown** - Largest loss from peak

## Exit Conditions

The strategy exits positions for 3 reasons:

### 1. **Convergence** (Most Common)
- When spread tightens to < 0.1% (exit threshold)
- Usually happens within 30 seconds to 5 minutes
- Captures the arbitrage spread as profit

### 2. **Stop-Loss** (Risk Management)
- When loss exceeds 3% of entry spread
- Triggers if divergence swings opposite direction
- Prevents catastrophic losses on black swan events

### 3. **Timeout** (Forced Exit)
- After 10 minutes without convergence
- Meme coins should revert within this window
- If not, position is assumed "stuck" and closed

## Volatility Calculation

Volatility is calculated using:
1. **Price History**: Last 100 price points (updates every 800ms)
2. **Standard Deviation**: Measures variance around mean price
3. **Normalization**: Divided by current price to get % volatility
4. **Threshold**: Considered "high" if > 2% OR recent divergence > entry threshold

**Formula**:
```
volatility = StdDev(prices) / mean_price
high_volatility = volatility > 0.02 OR |divergence| > entry_threshold
```

## Expected Performance (DRY-RUN Estimates)

Based on meme coin behavior:

| Metric | Estimate | Notes |
|--------|----------|-------|
| Opportunities/Hour | 10-20 | High frequency |
| Avg Entry Spread | 1.0-1.5% | Larger than regular arb |
| Avg Convergence Time | 30sec-5min | Quick reversion |
| Win Rate | 60-75% | Lower due to volatility |
| Avg Win | 0.5-0.8% | Spread capture |
| Avg Loss | 0.8-1.2% | Stop-loss realized |
| Sharpe Ratio | 0.5-1.0 | Lower than stable arbs |
| Max Drawdown | 3-5% | Due to stop-loss |

**Capital Efficiency**:
- Position size: $250 × 2 legs = $500 per trade
- Max positions: 3 = $1,500 max exposure
- Annual projection (conservative): $5,000-$15,000 on $1,500 capital

## Testing the DRY-Run

### View Simulated Trades

All trades are logged to stdout. Watch for:
1. `[MEME-VOL] Opportunity` - potential trades
2. `[DRY-RUN]` - what would be traded
3. `[MEME-VOL] Closed` - simulated fills and PnL
4. Status reports every 10 seconds

### Run Unit Tests

```bash
make test  # Runs all tests including meme volatility
go test ./internal/strategy -run MemeVolatility -v  # Meme-specific tests only
```

### Test Coverage

Tests verify:
- ✓ Engine initialization
- ✓ Price history and volatility calculation
- ✓ Entry/exit threshold logic
- ✓ Stop-loss and timeout logic
- ✓ Dry-run mode behavior
- ✓ Max positions constraint
- ✓ PnL calculation

## Troubleshooting

### No Opportunities Detected
- **Cause**: Meme coins not in order book or insufficient volatility
- **Solution**: Check if meme coin symbols are available on both exchanges
- **Check Logs**: Look for `[MEME-VOL]` messages to confirm monitoring

### Positions Never Close
- **Cause**: Spreads not converging (unusual market conditions)
- **Solution**: Positions will auto-close after 10 minutes (timeout)
- **Override**: Can be force-closed manually

### High Slippage Warnings
- **Cause**: Large position size relative to order book depth
- **Solution**: Reduce `NotionalPerSideUSDT` (currently $250)
- **Test**: Start with $100 per leg

### Volatility Score Always 0
- **Cause**: Insufficient price history (needs > 2 points)
- **Solution**: Wait 30-60 seconds for history to build
- **Normal**: Volatility updates as prices stream in

## Transitioning to Live Trading

When ready to enable real trading:

1. **Backup Current Settings**: Save dry-run config
2. **Start with Small Size**: Reduce to $50-$100 per leg
3. **Monitor Carefully**: Watch first 10-20 trades
4. **Verify Fills**: Ensure actual orders match simulated
5. **Increase Gradually**: Add $50 per leg each day if performing well
6. **Full Allocation**: Scale to full position size after 1 week

**Example Progression**:
```
Day 1: $50/leg (3 positions = $300 risk)
Day 2-3: $75/leg ($450 risk)
Day 4-5: $100/leg ($600 risk)
Week 2: $150/leg ($900 risk)
Week 3: $200/leg ($1200 risk)
Week 4: $250/leg ($1500 risk) - Full allocation
```

## Files Created

- ✅ [internal/strategy/meme_volatility.go] (360+ lines) - Core engine
- ✅ [internal/strategy/meme_volatility_test.go] (390+ lines) - Unit tests
- ✅ [MEME_VOLATILITY_DRY_RUN.md] (This file) - Documentation

## See Also

- [QUICK_START.md] - Quick reference for all strategies
- [STABLECOIN_ARBITRAGE.md] - Peg deviation strategy
- [UPGRADE_SUMMARY.md] - Technical overview
- [internal/strategy/strategy.go] - Regular delta-neutral arbitrage

---

**Status**: ✅ DRY-RUN Ready
**Real Trading**: ❌ Disabled (safety feature)
**Activation**: Manual (when user approves)
