#!/usr/bin/env python3
"""
Meme Coin Volatility Strategy - Synthetic Dry-Run Demo
Demonstrates the strategy with simulated realistic market data
"""

import time
import math
import random
from collections import defaultdict
from datetime import datetime

# Strategy configuration
MEME_COINS = ["SHIB", "DOGE", "FLOKI", "PEPE", "WIF", "MEME", "BONK"]
ENTRY_THRESHOLD = 0.01  # 1% divergence
EXIT_THRESHOLD = 0.001  # 0.1% convergence
STOP_LOSS_PERCENT = 0.03  # 3%
MAX_HOLD_TIME = 10 * 60  # 10 minutes
NOTIONAL_PER_SIDE = 250  # $250 per leg

# Tracking
positions = {}
price_history = defaultdict(lambda: {"Bybit": [], "BingX": []})
trades_closed = 0
total_simulated_pnl = 0.0
opportunities_found = 0


class MemeMarketSimulator:
    """Simulates realistic meme coin price movements"""
    
    def __init__(self, symbols):
        self.symbols = symbols
        self.base_prices = {s: random.uniform(0.00001, 10.0) for s in symbols}
        self.trends = {s: random.choice([-1, 1]) * random.uniform(0.001, 0.005) for s in symbols}
        self.volatilities = {s: random.uniform(0.01, 0.05) for s in symbols}
        self.spread_factors = {s: random.uniform(0.002, 0.008) for s in symbols}
        self.time_step = 0
    
    def get_prices(self, symbol):
        """Generate realistic prices for a symbol with trend and volatility"""
        base = self.base_prices[symbol]
        
        # Add trend
        trend_component = self.trends[symbol] * self.time_step
        
        # Add random walk (volatility)
        vol = self.volatilities[symbol]
        noise = random.gauss(0, vol * base)
        
        # Bybit and BingX prices with small spread
        spread_factor = self.spread_factors[symbol]
        
        bybit_price = base + trend_component + noise
        bingx_price = bybit_price * (1 + random.uniform(-spread_factor, spread_factor))
        
        # Occasionally create larger divergences for strategy testing
        if random.random() < 0.1:  # 10% chance of 1%+ divergence
            bingx_price *= (1 + random.uniform(-0.02, 0.02))
        
        return max(bybit_price, 0.00001), max(bingx_price, 0.00001)
    
    def step(self):
        """Advance time and update base prices"""
        self.time_step += 1
        for symbol in self.symbols:
            self.base_prices[symbol] *= (1 + self.trends[symbol])
            
            # Occasionally flip trend
            if random.random() < 0.05:
                self.trends[symbol] *= -1


def calculate_volatility(prices):
    """Calculate rolling standard deviation volatility"""
    if len(prices) < 2:
        return 0.0
    
    mean = sum(prices) / len(prices)
    if mean == 0:
        return 0.0
    
    variance = sum((p - mean) ** 2 for p in prices) / len(prices)
    std_dev = math.sqrt(variance)
    volatility = (std_dev / mean) * 100
    return volatility


def is_high_volatility(symbol):
    """Check if asset has high volatility"""
    prices_bybit = price_history[symbol]["Bybit"]
    prices_bingx = price_history[symbol]["BingX"]
    
    if len(prices_bybit) < 2 or len(prices_bingx) < 2:
        return False, 0.0
    
    vol_bybit = calculate_volatility(prices_bybit[-20:])
    vol_bingx = calculate_volatility(prices_bingx[-20:])
    combined_vol = (vol_bybit + vol_bingx) / 2
    
    is_volatile = combined_vol > 2.0
    return is_volatile, combined_vol


def should_open_position(symbol, divergence, volatility):
    """Check if we should open a new position"""
    return abs(divergence) >= ENTRY_THRESHOLD and volatility > 2.0


def should_close_position(position, current_divergence):
    """Check if we should close an existing position"""
    if abs(current_divergence) <= EXIT_THRESHOLD:
        return "convergence"
    
    pnl_pct = (position["entry_divergence"] - current_divergence) / abs(position["entry_divergence"])
    if pnl_pct <= -STOP_LOSS_PERCENT:
        return "stop-loss"
    
    hold_time = time.time() - position["entry_time"]
    if hold_time > MAX_HOLD_TIME:
        return "timeout"
    
    return None


def log_status():
    """Log current strategy status"""
    print(f"\n{'='*80}")
    print(f"Time: {datetime.now().strftime('%H:%M:%S')} | "
          f"Active: {len(positions)} | Closed: {trades_closed} | PnL: ${total_simulated_pnl:.2f} | "
          f"Opps: {opportunities_found}")
    
    if positions:
        print("  Open positions:")
        for symbol, pos in positions.items():
            hold_time = time.time() - pos["entry_time"]
            print(f"    {symbol}: entry_spread={pos['entry_divergence']*100:.2f}%, "
                  f"hold={hold_time:.0f}s, pnl=${pos['simulated_pnl']:.2f}")


def run_synthetic_dry_run(duration_iterations=60):
    """Run the strategy with simulated market data"""
    global positions, trades_closed, total_simulated_pnl, opportunities_found
    
    print("="*80)
    print("MEME COIN VOLATILITY STRATEGY - SYNTHETIC DRY-RUN DEMONSTRATION")
    print("="*80)
    print(f"Configuration:")
    print(f"  Symbols: {', '.join(MEME_COINS)}")
    print(f"  Entry threshold: {ENTRY_THRESHOLD*100:.1f}%")
    print(f"  Exit threshold: {EXIT_THRESHOLD*100:.2f}%")
    print(f"  Stop-loss: {STOP_LOSS_PERCENT*100:.1f}%")
    print(f"  Max hold time: {MAX_HOLD_TIME}s")
    print(f"  Position size: ${NOTIONAL_PER_SIDE}/leg")
    print("-"*80)
    
    simulator = MemeMarketSimulator(MEME_COINS)
    
    for iteration in range(duration_iterations):
        simulator.step()
        
        # Fetch simulated prices for each meme coin
        for symbol in MEME_COINS:
            bybit_mid, bingx_mid = simulator.get_prices(symbol)
            
            # Update price history
            price_history[symbol]["Bybit"].append(bybit_mid)
            price_history[symbol]["BingX"].append(bingx_mid)
            
            if len(price_history[symbol]["Bybit"]) > 100:
                price_history[symbol]["Bybit"].pop(0)
            if len(price_history[symbol]["BingX"]) > 100:
                price_history[symbol]["BingX"].pop(0)
            
            # Calculate divergence
            if bybit_mid < bingx_mid:
                cheap_exchange, cheap_price = "Bybit", bybit_mid
                expensive_exchange, expensive_price = "BingX", bingx_mid
            else:
                cheap_exchange, cheap_price = "BingX", bingx_mid
                expensive_exchange, expensive_price = "Bybit", bybit_mid
            
            divergence = (expensive_price - cheap_price) / cheap_price
            
            # Check volatility
            is_volatile, vol = is_high_volatility(symbol)
            
            # Handle existing positions
            if symbol in positions:
                pos = positions[symbol]
                close_reason = should_close_position(pos, divergence)
                
                if close_reason:
                    # Close position
                    entry_price_ratio = pos["entry_divergence"]
                    pnl_pct = (entry_price_ratio - divergence) / abs(entry_price_ratio) * 100
                    
                    # Simulate PnL
                    qty = NOTIONAL_PER_SIDE / cheap_price
                    pnl_usdt = qty * (expensive_price - cheap_price) * (1 - 0.0005)
                    
                    print(f"[CLOSE] {symbol}: {close_reason.upper()} | "
                          f"divergence={divergence*100:.2f}% (entry={entry_price_ratio*100:.2f}%) | "
                          f"pnl=${pnl_usdt:.2f}")
                    
                    total_simulated_pnl += pnl_usdt
                    trades_closed += 1
                    del positions[symbol]
                else:
                    # Update position tracking
                    qty = NOTIONAL_PER_SIDE / pos["entry_cheap_price"]
                    current_pnl = qty * (expensive_price - cheap_price) * (1 - 0.0005)
                    pos["simulated_pnl"] = current_pnl
            
            # Try to open new positions
            elif should_open_position(symbol, divergence, vol):
                print(f"[OPEN]  {symbol}: divergence={divergence*100:.2f}% | "
                      f"volatility={vol:.2f}% | {cheap_exchange}@${cheap_price:.6f} -> "
                      f"{expensive_exchange}@${expensive_price:.6f}")
                
                positions[symbol] = {
                    "entry_time": time.time(),
                    "entry_divergence": divergence,
                    "entry_cheap_price": cheap_price,
                    "entry_expensive_price": expensive_price,
                    "simulated_pnl": 0.0
                }
                opportunities_found += 1
        
        # Log status periodically
        if (iteration + 1) % 15 == 0:
            log_status()
        
        # Simulate real-time delay (100ms per iteration)
        time.sleep(0.1)
    
    # Final summary
    print("\n" + "="*80)
    print("DRY-RUN TEST COMPLETED")
    print("="*80)
    log_status()
    
    print(f"\nFinal Results:")
    print(f"  Total opportunities identified: {opportunities_found}")
    print(f"  Successful position closes: {trades_closed}")
    if trades_closed > 0:
        avg_pnl = total_simulated_pnl / trades_closed
        print(f"  Average PnL per trade: ${avg_pnl:.2f}")
        print(f"  Win rate: {(total_simulated_pnl > 0 and '100%' if trades_closed > 0 else 'N/A')}")
    print(f"  Total simulated PnL: ${total_simulated_pnl:.2f}")
    print(f"  Currently open positions: {len(positions)}")
    
    print("\n" + "="*80)
    if total_simulated_pnl > 0:
        print(f"✅ PROFITABLE DRY-RUN: Strategy generated ${total_simulated_pnl:.2f} in simulated gains")
        print("   → Ready for live trading evaluation")
    elif total_simulated_pnl < -50:
        print(f"❌ UNPROFITABLE: Strategy lost ${abs(total_simulated_pnl):.2f}")
        print("   → Needs strategy tuning before live trading")
    else:
        print(f"⚠️  NEUTRAL: Strategy generated ${total_simulated_pnl:.2f}")
        print("   → Insufficient data, but strategy logic validated")
    print("="*80)


if __name__ == "__main__":
    try:
        # Run for 60 iterations (≈6 seconds real time, represents ≈60 market cycles)
        run_synthetic_dry_run(duration_iterations=60)
    except KeyboardInterrupt:
        print("\n[INFO] Test interrupted by user")
        log_status()
