#!/usr/bin/env python3
"""
Test script for meme coin volatility strategy dry-run
Connects to Bybit and BingX to fetch real price data and test the strategy logic
"""

import requests
import time
import math
import json
import warnings
from collections import defaultdict
from datetime import datetime

# Suppress SSL warnings for testing
warnings.filterwarnings('ignore', message='Unverified HTTPS request')

# Meme coins to monitor
MEME_COINS = ["SHIB", "DOGE", "FLOKI", "PEPE", "WIF", "MEME", "BONK"]

# Strategy thresholds
ENTRY_THRESHOLD = 0.01  # 1% divergence
EXIT_THRESHOLD = 0.001  # 0.1% convergence
STOP_LOSS_PERCENT = 0.03  # 3%
MAX_HOLD_TIME = 10 * 60  # 10 minutes
NOTIONAL_PER_SIDE = 250  # $250 per leg

# Tracking
positions = {}  # {symbol: position_data}
price_history = defaultdict(lambda: defaultdict(list))  # {symbol: {exchange: [prices]}}
trades_closed = 0
total_simulated_pnl = 0.0
opportunities_found = 0


def fetch_bybit_price(symbol):
    """Fetch current price from Bybit"""
    try:
        url = f"https://api.bybit.com/v5/market/tickers?category=linear&symbol={symbol}USDT"
        response = requests.get(url, timeout=5, verify=False)
        if response.status_code == 200:
            data = response.json()
            if data.get("result") and data["result"].get("list"):
                ticker = data["result"]["list"][0]
                bid = float(ticker.get("bid1Price", 0))
                ask = float(ticker.get("ask1Price", 0))
                mid = (bid + ask) / 2
                return mid, bid, ask
    except Exception as e:
        print(f"[ERROR] Failed to fetch Bybit price for {symbol}: {e}")
    return None, None, None


def fetch_bingx_price(symbol):
    """Fetch current price from BingX"""
    try:
        url = f"https://open-api.bingx.com/openApi/spot/v1/ticker/24h?symbol={symbol}-USDT"
        response = requests.get(url, timeout=5, verify=False)
        if response.status_code == 200:
            data = response.json()
            if data.get("data"):
                tick = data["data"]
                bid = float(tick.get("bid", 0)) if tick.get("bid") else float(tick.get("lastPrice", 0))
                ask = float(tick.get("ask", 0)) if tick.get("ask") else float(tick.get("lastPrice", 0))
                mid = (bid + ask) / 2
                return mid, bid, ask
    except Exception as e:
        print(f"[ERROR] Failed to fetch BingX price for {symbol}: {e}")
    return None, None, None


def calculate_volatility(prices):
    """Calculate rolling standard deviation volatility"""
    if len(prices) < 2:
        return 0.0
    
    mean = sum(prices) / len(prices)
    if mean == 0:
        return 0.0
    
    variance = sum((p - mean) ** 2 for p in prices) / len(prices)
    std_dev = math.sqrt(variance)
    volatility = (std_dev / mean) * 100  # Percentage volatility
    return volatility


def is_high_volatility(symbol, prices_bybit, prices_bingx):
    """Check if asset has high volatility (dual-gate logic)"""
    # Need at least 2 prices for volatility calculation
    if len(prices_bybit) < 2 or len(prices_bingx) < 2:
        return False, 0.0
    
    vol_bybit = calculate_volatility(prices_bybit[-20:])  # Last 20 prices
    vol_bingx = calculate_volatility(prices_bingx[-20:])
    combined_vol = (vol_bybit + vol_bingx) / 2
    
    # High volatility threshold: > 2%
    is_volatile = combined_vol > 2.0
    return is_volatile, combined_vol


def should_open_position(symbol, divergence, volatility):
    """Check if we should open a new position"""
    # Requires both divergence AND volatility thresholds
    return abs(divergence) >= ENTRY_THRESHOLD and volatility > 2.0


def should_close_position(position, current_divergence):
    """Check if we should close an existing position"""
    # Check convergence (exit threshold)
    if abs(current_divergence) <= EXIT_THRESHOLD:
        return "convergence"
    
    # Check stop-loss
    pnl_pct = (position["entry_divergence"] - current_divergence) / abs(position["entry_divergence"])
    if pnl_pct <= -STOP_LOSS_PERCENT:
        return "stop-loss"
    
    # Check timeout
    hold_time = time.time() - position["entry_time"]
    if hold_time > MAX_HOLD_TIME:
        return "timeout"
    
    return None


def log_status():
    """Log current strategy status"""
    print(f"\n{'='*80}")
    print(f"Timestamp: {datetime.now().strftime('%Y-%m-%d %H:%M:%S')}")
    print(f"Active Positions: {len(positions)}")
    print(f"Closed Trades: {trades_closed}")
    print(f"Simulated PnL: ${total_simulated_pnl:.2f}")
    print(f"Opportunities Found: {opportunities_found}")
    
    if positions:
        print("\nOpen Positions:")
        for symbol, pos in positions.items():
            hold_time = time.time() - pos["entry_time"]
            current_pnl = pos["simulated_pnl"]
            print(f"  {symbol}: entry_spread={pos['entry_divergence']*100:.2f}%, "
                  f"hold_time={hold_time:.0f}s, simulated_pnl=${current_pnl:.2f}")


def run_dry_run(duration_seconds=120):
    """Run the meme coin volatility strategy in dry-run mode"""
    global positions, trades_closed, total_simulated_pnl, opportunities_found
    
    print(f"[MEME-VOL] Starting dry-run test for {duration_seconds} seconds")
    print(f"[MEME-VOL] Monitoring symbols: {', '.join(MEME_COINS)}")
    print(f"[MEME-VOL] Entry threshold: {ENTRY_THRESHOLD*100:.1f}%")
    print(f"[MEME-VOL] Exit threshold: {EXIT_THRESHOLD*100:.2f}%")
    print(f"[MEME-VOL] Stop-loss: {STOP_LOSS_PERCENT*100:.1f}%")
    print(f"[MEME-VOL] Max hold time: {MAX_HOLD_TIME}s\n")
    
    start_time = time.time()
    iteration = 0
    
    while time.time() - start_time < duration_seconds:
        iteration += 1
        
        # Fetch prices for each meme coin
        for symbol in MEME_COINS:
            bybit_mid, bybit_bid, bybit_ask = fetch_bybit_price(symbol)
            bingx_mid, bingx_bid, bingx_ask = fetch_bingx_price(symbol)
            
            # Debug: print first iteration prices
            if iteration == 1:
                print(f"[DEBUG] {symbol} - Bybit: ${bybit_mid}, BingX: ${bingx_mid}")
            
            if bybit_mid is None or bingx_mid is None:
                continue
            
            # Update price history
            price_history[symbol]["Bybit"].append(bybit_mid)
            price_history[symbol]["BingX"].append(bingx_mid)
            
            # Keep history limited to 100 prices for volatility calc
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
            is_volatile, vol = is_high_volatility(symbol, 
                                                   price_history[symbol]["Bybit"],
                                                   price_history[symbol]["BingX"])
            
            # Handle existing positions
            if symbol in positions:
                pos = positions[symbol]
                close_reason = should_close_position(pos, divergence)
                
                if close_reason:
                    # Close position
                    current_price_ratio = divergence
                    entry_price_ratio = pos["entry_divergence"]
                    pnl_pct = (entry_price_ratio - current_price_ratio) / abs(entry_price_ratio) * 100
                    
                    # Simulate PnL (simplified: assume perfect fills)
                    qty = NOTIONAL_PER_SIDE / cheap_price
                    pnl_usdt = qty * (expensive_price - cheap_price) * (1 - 0.0005)  # 0.05% fee
                    
                    print(f"[MEME-VOL] Closed {symbol}: {close_reason} "
                          f"(divergence={divergence*100:.2f}%, entry={entry_price_ratio*100:.2f}%, "
                          f"simulated_pnl=${pnl_usdt:.2f})")
                    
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
                print(f"[MEME-VOL] Opportunity: {symbol} at {divergence*100:.2f}% divergence "
                      f"(volatility={vol:.2f}%, buy={cheap_exchange} at ${cheap_price:.6f}, "
                      f"sell={expensive_exchange} at ${expensive_price:.6f})")
                
                positions[symbol] = {
                    "entry_time": time.time(),
                    "entry_divergence": divergence,
                    "entry_cheap_price": cheap_price,
                    "entry_expensive_price": expensive_price,
                    "entry_cheap_exchange": cheap_exchange,
                    "entry_expensive_exchange": expensive_exchange,
                    "simulated_pnl": 0.0
                }
                opportunities_found += 1
        
        # Log status every 10 iterations
        if iteration % 10 == 0:
            log_status()
        
        # Sleep before next iteration
        time.sleep(1)
    
    # Final report
    print("\n" + "="*80)
    print("DRY-RUN TEST COMPLETED")
    print("="*80)
    log_status()
    print(f"\nSummary:")
    print(f"  Total opportunities found: {opportunities_found}")
    print(f"  Successful closes: {trades_closed}")
    if trades_closed > 0:
        avg_pnl = total_simulated_pnl / trades_closed
        print(f"  Average PnL per trade: ${avg_pnl:.2f}")
    print(f"  Total simulated PnL: ${total_simulated_pnl:.2f}")
    
    if total_simulated_pnl > 0:
        print(f"\n✅ DRY-RUN PROFITABLE: Strategy generated ${total_simulated_pnl:.2f} in simulated gains")
    else:
        print(f"\n⚠️  DRY-RUN LOSS: Strategy generated ${total_simulated_pnl:.2f} in simulated losses")


if __name__ == "__main__":
    print("Meme Coin Volatility Strategy - Dry-Run Test")
    print("Using real price data from Bybit and BingX")
    print("-" * 80)
    
    try:
        # Run for 2 minutes
        run_dry_run(duration_seconds=120)
    except KeyboardInterrupt:
        print("\n[INFO] Test interrupted by user")
        log_status()
