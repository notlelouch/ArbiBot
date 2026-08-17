# Testing Meme Volatility DRY-RUN: Quick Guide

## What's New?

A **third parallel strategy** has been added to your bot:
1. Regular Delta-Neutral Arbitrage (existing)
2. Stablecoin Peg Deviation (existing)
3. **NEW: Meme Coins Volatility Trading (DRY-RUN)**

## Important: DRY-RUN MODE

✅ **This strategy is 100% simulation - NO REAL MONEY AT RISK**
- Trades are logged but not placed
- Simulated PnL is calculated
- Perfect for validation and backtesting

## What to Expect

When you run the bot, it will now:

1. Monitor 7 meme coins: **SHIB, DOGE, FLOKI, PEPE, WIF, MEME, BONK**
2. Update volatility every 800ms
3. Scan for divergence opportunities
4. Log simulated trades:
   ```
   [MEME-VOL] Opportunity: SHIB at 1.24% divergence (volatility=3.45%)
   [DRY-RUN] Meme SHIB: would open LONG on Bybit @ 0.00001000 / SHORT on BingX...
   [MEME-VOL] Closed SHIB: converged (spread=0.08%, hold=45s, PnL=2.50)
   ```
5. Report simulated PnL every 10 seconds

## How to Run

```bash
# Build
make clean && make build

# Run (all 3 strategies start automatically)
./bin/arbibot-darwin
```

Watch the logs for `[MEME-VOL]` messages to see simulated trades.

## Key Differences from Regular Arbitrage

| Parameter | Regular Arb | Stablecoin | **Meme (NEW)** |
|-----------|-------------|-----------|--------------|
| Entry Threshold | 0.5% | 0.3% | **1.0%** |
| Exit Threshold | 4% (convergence) | 0.05% | **0.1%** |
| Position Size | 10% capital | $1,000 | **$250** |
| Leverage | 10x | 1x | **1x** |
| Max Hold Time | Unlimited | Unlimited | **10 min** |
| Stop-Loss | None | None | **3%** |
| Risk Level | Medium | Very Low | **HIGH** |
| Status | Live Trading | Live Trading | **DRY-RUN ONLY** |

## Expected DRY-RUN Output

Every 10 seconds you should see status like:
```
[MEME-VOL] DRY-RUN: Active positions: 2, Simulated PnL: 7.50 USDT, Closed Trades: 3
  SHIB: 2500.0000 units, entry spread=1.12%, hold time=23s
  DOGE: 500.0000 units, entry spread=1.05%, hold time=67s
```

**What this means**:
- 2 active (simulated) positions
- Cumulative fake profit: 7.50 USDT
- 3 completed simulation runs
- Hold times and spreads being tracked

## Tuning the DRY-RUN

To experiment with different settings:

Edit [cmd/arbibot/main.go] around line 68:

```go
memeCfg := strategy.MemeVolatilityConfig{
    EntryThreshold:        0.01,   // 1% - try 0.008 for more trades
    ExitThreshold:         0.001,  // 0.1% - try 0.0005 for tighter
    MaxPositions:          3,      // Max 3 concurrent
    NotionalPerSideUSDT:   250,    // $250 per leg
    MaxAdds:               2,      // Conservative
    MaxVolatilityHoldTime: 10 * time.Minute,
    StopLossPercent:       3.0,    // 3% max loss
    Symbols:               []string{"SHIB", "DOGE", "FLOKI", "PEPE", "WIF", "MEME", "BONK"},
}
```

Rebuild and run to test new settings:
```bash
make build
./bin/arbibot-darwin
```

## Testing Checklist

As you run the dry-run, verify:

- [ ] Bot starts and initializes all 3 strategies
- [ ] See `[MEME-VOL]` log messages appearing
- [ ] Status reports show simulated PnL every 10 seconds
- [ ] Positions are opened and closed automatically
- [ ] Simulated PnL accumulates over time
- [ ] No errors in `[ERROR]` logs (warnings are OK)
- [ ] All 3 strategies run in parallel without interference

## Example Test Scenarios

### Scenario 1: Baseline Run (5 minutes)
1. Start bot
2. Watch logs for 5 minutes
3. Note:
   - Number of opportunities detected
   - Average PnL per trade
   - Largest single trade
   - Volatility pattern

### Scenario 2: Aggressive Tuning
1. Reduce entry threshold to 0.008 (0.8% vs 1%)
2. Reduce hold time to 5 minutes
3. Rebuild and run
4. Compare: more trades but smaller PnL?

### Scenario 3: Conservative Tuning
1. Increase entry threshold to 0.015 (1.5%)
2. Increase hold time to 15 minutes
3. Increase stop-loss to 5%
4. Rebuild and run
5. Compare: fewer but larger trades?

## Reading the Logs

### Entry Signal
```
[MEME-VOL] Opportunity: SHIB at 1.24% divergence (volatility=3.45%)
```
✓ Divergence exceeded 1% threshold ✓ Volatility > 2%

### Dry-Run Trade
```
[DRY-RUN] Meme SHIB: would open LONG on Bybit @ 0.00001000 / SHORT on BingX @ 0.00001010 (spread=1.00%, vol=3.45%)
```
✓ This would be sent as real orders (but isn't, in dry-run)

### Position Closed
```
[MEME-VOL] Closed SHIB: closed 2500 units with PnL=2.50 USDT (spread=0.08%, hold=45s, reason=converged, cumulative PnL=7.50, trades=3)
```
- ✓ 2500 units closed
- ✓ Profit: 2.50 USDT
- ✓ Spread tightened to 0.08%
- ✓ Held for 45 seconds
- ✓ Closed due to convergence (not stop-loss)
- ✓ Total PnL so far: 7.50
- ✓ 3 trades completed

## Common Questions

**Q: Why are all trades simulated?**
A: Meme coins are high-risk. This lets us validate the strategy safely first.

**Q: When will it go live?**
A: You'll need to manually enable it. Instructions will be provided once dry-run is validated.

**Q: What if I want to test with real orders?**
A: Don't yet - dry-run first validates the logic. We'll add a safety parameter to enable live trading.

**Q: Why only 7 meme coins?**
A: These are the most liquid across Bybit + BingX. Can be expanded in config.

**Q: What's the simulated volatility based on?**
A: Real price movements from the WebSocket feed. 100-price rolling window.

**Q: Why no real PnL if positions close profitably?**
A: Dry-run mode = no real orders placed = fake fills = simulated PnL only.

## Collecting Data

To analyze the dry-run performance, save logs:

```bash
# Run with output to file
./bin/arbibot-darwin 2>&1 | tee meme_dryrun_results.log

# Later, analyze meme trades
grep "\[MEME-VOL\]" meme_dryrun_results.log | tail -100
```

This gives you:
- Total simulated trades
- Average PnL per trade
- Volatility patterns
- Convergence times
- Exit reasons (converged vs stop-loss vs timeout)

## Next Steps

After validating the dry-run:

1. **Collect 1-2 hours of dry-run data**
2. **Analyze simulated PnL and win rate**
3. **Share results** - confirm performance looks good
4. **Decide on live trading** - if > 70% win rate, consider enabling
5. **Start with small size** - $50-100 per leg initially
6. **Scale gradually** - increase $50 per leg per day

## Troubleshooting

**No meme coin log messages?**
- Check if SHIB, DOGE, FLOKI are tradeable on both exchanges
- Verify WebSocket connections are healthy (check other strategy logs)
- Ensure bot initialization completed (look for "ready" messages)

**Too many opportunities?**
- Increase EntryThreshold to 0.015 (1.5%)
- Increase ExitThreshold to 0.002 (0.2%)
- Reduce meme coin list to fewer symbols

**Not enough opportunities?**
- Decrease EntryThreshold to 0.008 (0.8%)
- Decrease ExitThreshold to 0.0005 (0.05%)
- Add more meme coins to Symbols list

**Positions never close?**
- Increase ExitThreshold - spreads may not converge fully
- Reduce MaxVolatilityHoldTime - force-close sooner

## Performance Tips

To maximize dry-run learning:

1. **Run during active hours** - More trading volume = better signals
2. **Monitor multiple sessions** - Different patterns at different times
3. **Note volatility patterns** - When do meme coins spike?
4. **Track convergence times** - How long until spreads normalize?
5. **Watch for correlations** - Do similar memes move together?

---

**Status**: ✅ DRY-RUN ACTIVE
**Real Trading**: ❌ DISABLED (simulation only)
**Next**: Run it and share results!
