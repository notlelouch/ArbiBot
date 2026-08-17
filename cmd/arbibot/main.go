package main

import (
	"context"
	"log"
	"math"
	"notlelouch/ArbiBot/internal/arbitrage"
	"notlelouch/ArbiBot/internal/config"
	"notlelouch/ArbiBot/internal/exchange/bingx"
	"notlelouch/ArbiBot/internal/exchange/bybit"
	"notlelouch/ArbiBot/internal/strategy"
	"notlelouch/ArbiBot/internal/trader"
	"notlelouch/ArbiBot/internal/ui"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"
)

func runArbitrageMonitoring(ctx context.Context, ad *ui.ArbitrageDashboard, coins []string, cfg *config.Config, engine *strategy.Engine) {
	// Only Bybit and BingX are used for real data (KuCoin/Hyperliquid are blocked on this network)
	bybitClient := bybit.NewBybitWS(cfg.Bybit.Testnet)

	// Create a context with timeout for initial connection (10 seconds)
	connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	log.Println("[DEBUG] Connecting to Bybit...")
	if err := bybitClient.Connect(connectCtx); err != nil {
		log.Printf("[ERROR] Failed to connect to Bybit: %v\n", err)
		log.Println("[INFO] Running in DEMO mode with sample arbitrage data...")
		runDemoMode(ctx, ad, coins)
		return
	}
	log.Println("[DEBUG] Successfully connected to Bybit")

	// BingX is optional: if it fails to connect, fall back to Bybit-only spreads.
	bingxClient := bingx.NewBingXWS()
	bingxAvailable := true
	log.Println("[DEBUG] Connecting to BingX...")
	connectCtxBingX, cancelBingX := context.WithTimeout(ctx, 10*time.Second)
	defer cancelBingX()
	if err := bingxClient.Connect(connectCtxBingX); err != nil {
		log.Printf("[ERROR] Failed to connect to BingX: %v\n", err)
		bingxAvailable = false
	} else {
		log.Println("[DEBUG] Successfully connected to BingX")
	}

	// Initialize stablecoin peg arbitrage engine and monitor
	stablecoinSymbols := []string{"USDC", "USDT", "BUSD"}
	stablecoinCfg := strategy.StablecoinConfig{
		EntryThreshold:      0.003,  // 0.3% deviation required to enter
		ExitThreshold:       0.0005, // 0.05% convergence to exit (capture tiny tightening)
		MaxPositions:        5,      // up to 5 concurrent stablecoin pairs
		NotionalPerSideUSDT: 1000,   // $1000 per leg (tighter spreads = smaller positions)
		MaxAdds:             3,      // max 3 averages-in
		Symbols:             stablecoinSymbols,
	}
	var stablecoinEngine *strategy.StablecoinEngine
	if cfg.EnableLiveTrading && cfg.HasBybitCredentials() && cfg.HasBingXCredentials() {
		liveTrader := trader.NewLiveTrader(cfg.Bybit.APIKey, cfg.Bybit.APISecret, cfg.Bybit.Testnet, cfg.BingX.APIKey, cfg.BingX.APISecret, 1)
		stablecoinEngine = strategy.NewStablecoinEngine(stablecoinCfg, liveTrader)
		log.Printf("[INFO] Stablecoin peg-arb engine ready: symbols=%v, entryThreshold=0.3%%, exitThreshold=0.05%%", stablecoinSymbols)
	} else {
		stablecoinEngine = strategy.NewStablecoinEngine(stablecoinCfg, nil)
		log.Printf("[INFO] Stablecoin peg-arb engine ready (dry-run): symbols=%v", stablecoinSymbols)
	}

	stablecoinMonitor := strategy.NewStablecoinMonitor(stablecoinSymbols, 0.002) // notify on 0.2%+ deviations

	// Initialize meme coin / new listings volatility-based arbitrage (DRY-RUN MODE)
	// This strategy targets high-volatility assets (meme coins, newly listed tokens)
	// and trades on larger divergences (1-2% vs 0.5% for regular arbs)
	memeCoins := []string{"SHIB", "DOGE", "FLOKI", "PEPE", "WIF", "MEME", "BONK"}
	memeCfg := strategy.MemeVolatilityConfig{
		EntryThreshold:        0.01,  // 1% divergence to open
		ExitThreshold:         0.001, // 0.1% convergence to close
		MaxPositions:          3,     // max 3 concurrent meme positions
		NotionalPerSideUSDT:   250,   // smaller positions due to higher volatility
		MaxAdds:               2,     // more conservative averaging
		MaxVolatilityHoldTime: 10 * time.Minute, // force-close after 10 minutes
		StopLossPercent:       3.0,   // 3% stop-loss
		Symbols:               memeCoins,
	}
	// ALWAYS dry-run mode for meme coins (no real orders)
	memeVolatilityEngine := strategy.NewMemeVolatilityEngine(memeCfg, nil)
	log.Printf("[INFO] Meme coin volatility engine ready (DRY-RUN): symbols=%v, entryThreshold=1%%, maxHold=10min", memeCoins)

	// Wait for order books to be populated
	log.Println("[DEBUG] Waiting for order book updates...")
	time.Sleep(2000 * time.Millisecond)

	// Start updating arbitrage data for each coin
	var wg sync.WaitGroup
	for _, coin := range coins {
		wg.Add(1)
		go func(symbol string) {
			defer wg.Done()

			// Subscribe to order book(s)
			if err := bybitClient.SubscribeToOrderBook(symbol); err != nil {
				log.Printf("Failed to subscribe to Bybit order book for %s: %v\n", symbol, err)
				return
			}
			if bingxAvailable {
				if err := bingxClient.SubscribeToOrderBook(symbol); err != nil {
					log.Printf("Failed to subscribe to BingX order book for %s: %v\n", symbol, err)
				}
			}

			// Run arbitrage logic continuously in a goroutine
			ticker := time.NewTicker(400 * time.Millisecond)
			defer ticker.Stop()

			for {
				select {
				case <-ticker.C:
					if !bingxAvailable {
						continue
					}

					bybitBook, err := bybitClient.GetOrderBook(symbol)
					if err != nil || len(bybitBook.Bids) == 0 || len(bybitBook.Asks) == 0 {
						continue
					}
					bingxBook, err := bingxClient.GetOrderBook(symbol)
					if err != nil || len(bingxBook.Bids) == 0 || len(bingxBook.Asks) == 0 {
						continue
					}

					bybitBid, bybitAsk := bybitBook.Bids[0].Price, bybitBook.Asks[0].Price
					bingxBid, bingxAsk := bingxBook.Bids[0].Price, bingxBook.Asks[0].Price
					bybitMid := (bybitBid + bybitAsk) / 2
					bingxMid := (bingxBid + bingxAsk) / 2

					// True cross-exchange price divergence, using each exchange's own
					// mid price (NOT one exchange's bid vs the other's ask, which would
					// always be biased negative by the normal bid-ask spread cost).
					var cheapExchange, expensiveExchange string
					var cheapPrice, expensivePrice, divergence float64
					if bybitMid < bingxMid {
						cheapExchange, cheapPrice = "Bybit", bybitAsk
						expensiveExchange, expensivePrice = "BingX", bingxBid
						divergence = (bingxMid - bybitMid) / bybitMid * 100
					} else {
						cheapExchange, cheapPrice = "BingX", bingxAsk
						expensiveExchange, expensivePrice = "Bybit", bybitBid
						divergence = (bybitMid - bingxMid) / bingxMid * 100
					}

					profit := arbitrage.CalculateNetProfitPercentage(cheapPrice, expensivePrice)

					// Dry-run strategy: simulate long-cheap/short-expensive entries and
					// full-convergence exits, never places real orders.
					engine.Evaluate(symbol, cheapExchange, cheapPrice, expensiveExchange, expensivePrice, divergence)

					ad.SendCoinData(ui.CoinData{
						Symbol:       symbol,
						BuyExchange:  cheapExchange,
						BuyPrice:     cheapPrice,
						SellExchange: expensiveExchange,
						SellPrice:    expensivePrice,
						Profit:       profit,
						Spread:       divergence,
						Timestamp:    time.Now(),
					})
				case <-ctx.Done():
					return
				}
			}
		}(coin)
	}

	// Run stablecoin peg-arbitrage monitoring in parallel
	go func() {
		ticker := time.NewTicker(1000 * time.Millisecond) // Check stablecoin opportunities every second
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				// Collect latest prices for stablecoins from both exchanges
				for _, sc := range stablecoinSymbols {
					bybitBook, err := bybitClient.GetOrderBook(sc)
					if err == nil && len(bybitBook.Bids) > 0 && len(bybitBook.Asks) > 0 {
						bybitMid := (bybitBook.Bids[0].Price + bybitBook.Asks[0].Price) / 2
						stablecoinMonitor.UpdatePrice(sc, "Bybit", bybitMid)
					}

					if bingxAvailable {
						bingxBook, err := bingxClient.GetOrderBook(sc)
						if err == nil && len(bingxBook.Bids) > 0 && len(bingxBook.Asks) > 0 {
							bingxMid := (bingxBook.Bids[0].Price + bingxBook.Asks[0].Price) / 2
							stablecoinMonitor.UpdatePrice(sc, "BingX", bingxMid)
						}
					}
				}

				// Scan for stablecoin peg deviation opportunities
				if bingxAvailable {
					opportunities := stablecoinMonitor.ScanForOpportunities([]string{"Bybit", "BingX"}, stablecoinCfg.EntryThreshold)

					for _, opp := range opportunities {
						// Check if we already have a position in this symbol
						existingPos := stablecoinEngine.GetPositions()[opp.Symbol]
						if existingPos != nil {
							// Monitor existing position for convergence
							currentDeviation := stablecoinEngine.EvaluatePegDeviation(opp.CheapPrice, opp.ExpensivePrice)
							if stablecoinEngine.ShouldCloseStablecoinPosition(currentDeviation) {
								log.Printf("[STABLECOIN] Closing %s position: deviation has converged to %.4f%%", opp.Symbol, currentDeviation*100)
								if err := stablecoinEngine.ClosePosition(opp.Symbol, opp.CheapPrice, opp.ExpensivePrice); err != nil {
									log.Printf("[ERROR] Failed to close stablecoin %s: %v", opp.Symbol, err)
								}
							}
						} else {
							// No existing position: consider opening if opportunity is large enough
							log.Printf("[STABLECOIN] Opportunity detected: %s at %.4f%% deviation", opp.Symbol, opp.DeviationPct*100)
							if _, err := stablecoinEngine.OpenPosition(opp.Symbol, opp.CheapExch, opp.ExpensiveExch, opp.CheapPrice, opp.ExpensivePrice); err != nil {
								log.Printf("[WARNING] Failed to open stablecoin %s position: %v", opp.Symbol, err)
							}
						}
					}
				}

				// Log stablecoin position status every 5 seconds
				if time.Now().Unix()%5 == 0 {
					positions := stablecoinEngine.GetPositions()
					if len(positions) > 0 {
						log.Printf("[STABLECOIN] Active positions: %d, Realized PnL: %.2f USDT", len(positions), stablecoinEngine.GetTotalRealizedPnL())
						for sym, pos := range positions {
							currentSpread := (pos.EntryShortPx - pos.EntryLongPx) / pos.EntryLongPx * 100
							log.Printf("  %s: %.4f units, entry spread=%.4f%%, current spread est=%.4f%%", sym, pos.Qty, pos.EntryDeviation*100, currentSpread)
						}
					}
				}

			case <-ctx.Done():
				return
			}
		}
	}()

	// Run meme coin volatility monitoring in parallel (DRY-RUN MODE)
	go func() {
		ticker := time.NewTicker(800 * time.Millisecond) // Check meme opportunities every 800ms
		defer ticker.Stop()

		// Track price history for volatility calculation
		priceHistoryBybitByMeme := make(map[string][]float64)
		priceHistoryBingxByMeme := make(map[string][]float64)

		for {
			select {
			case <-ticker.C:
				// Collect latest prices for meme coins from both exchanges
				for _, mc := range memeCoins {
					bybitBook, err := bybitClient.GetOrderBook(mc)
					if err == nil && len(bybitBook.Bids) > 0 && len(bybitBook.Asks) > 0 {
						bybitMid := (bybitBook.Bids[0].Price + bybitBook.Asks[0].Price) / 2
						memeVolatilityEngine.UpdatePriceHistory(mc, "Bybit", bybitMid)

						// Track history for charting
						priceHistoryBybitByMeme[mc] = append(priceHistoryBybitByMeme[mc], bybitMid)
						if len(priceHistoryBybitByMeme[mc]) > 50 {
							priceHistoryBybitByMeme[mc] = priceHistoryBybitByMeme[mc][1:]
						}
					}

					if bingxAvailable {
						bingxBook, err := bingxClient.GetOrderBook(mc)
						if err == nil && len(bingxBook.Bids) > 0 && len(bingxBook.Asks) > 0 {
							bingxMid := (bingxBook.Bids[0].Price + bingxBook.Asks[0].Price) / 2
							memeVolatilityEngine.UpdatePriceHistory(mc, "BingX", bingxMid)

							// Track history
							priceHistoryBingxByMeme[mc] = append(priceHistoryBingxByMeme[mc], bingxMid)
							if len(priceHistoryBingxByMeme[mc]) > 50 {
								priceHistoryBingxByMeme[mc] = priceHistoryBingxByMeme[mc][1:]
							}

							// Calculate current divergence for meme coin
							divergence := (bingxMid - bybitMid) / bybitMid
							memeVolatilityEngine.RecordDivergence(mc, divergence)
						}
					}
				}

				// Scan for meme volatility opportunities
				if bingxAvailable {
					for _, mc := range memeCoins {
						bybitBook, err := bybitClient.GetOrderBook(mc)
						if err != nil || len(bybitBook.Bids) == 0 || len(bybitBook.Asks) == 0 {
							continue
						}

						bingxBook, err := bingxClient.GetOrderBook(mc)
						if err != nil || len(bingxBook.Bids) == 0 || len(bingxBook.Asks) == 0 {
							continue
						}

						bybitMid := (bybitBook.Bids[0].Price + bybitBook.Asks[0].Price) / 2
						bingxMid := (bingxBook.Bids[0].Price + bingxBook.Asks[0].Price) / 2

						var cheapExch, expensiveExch string
						var cheapPx, expensivePx float64
						if bybitMid < bingxMid {
							cheapExch, expensiveExch = "Bybit", "BingX"
							cheapPx, expensivePx = bybitMid, bingxMid
						} else {
							cheapExch, expensiveExch = "BingX", "Bybit"
							cheapPx, expensivePx = bingxMid, bybitMid
						}

						divergence := (expensivePx - cheapPx) / cheapPx

						// Check volatility
						vol, isVolatile := memeVolatilityEngine.IsHighVolatility(mc)

						// Try to open new position if conditions are met
						existingPos := memeVolatilityEngine.GetPositions()[mc]
						if existingPos == nil && isVolatile && memeVolatilityEngine.ShouldOpenMemePosition(divergence, vol) {
							log.Printf("[MEME-VOL] Opportunity: %s at %.2f%% divergence (volatility=%.2f%%)", mc, divergence*100, vol*100)
							if _, err := memeVolatilityEngine.OpenPosition(mc, cheapExch, expensiveExch, cheapPx, expensivePx, vol); err != nil {
								log.Printf("[DEBUG] Meme %s: dry-run, would simulate trade (or failed: %v)", mc, err)
							}
						} else if existingPos != nil {
							// Monitor existing position for exit conditions
							currentSpread := (expensivePx - cheapPx) / cheapPx
							reason := memeVolatilityEngine.ShouldCloseMemePosition(mc, currentSpread, existingPos)
							if reason != "" {
								log.Printf("[MEME-VOL] Closing %s: %s (spread=%.2f%%)", mc, reason, currentSpread*100)
								if err := memeVolatilityEngine.ClosePosition(mc, cheapPx, expensivePx, reason); err != nil {
									log.Printf("[ERROR] Failed to close meme %s: %v", mc, err)
								}
							}
						}
					}
				}

				// Log meme position status every 10 seconds
				if time.Now().Unix()%10 == 0 {
					positions := memeVolatilityEngine.GetPositions()
					if len(positions) > 0 {
						log.Printf("[MEME-VOL] DRY-RUN: Active positions: %d, Simulated PnL: %.2f USDT, Closed Trades: %d",
							len(positions), memeVolatilityEngine.GetTotalRealizedPnL(), memeVolatilityEngine.GetClosedTradeCount())
						for sym, pos := range positions {
							holdTime := time.Since(pos.EntryTime)
							log.Printf("  %s: %.6f units, entry spread=%.2f%%, hold time=%.0fs", sym, pos.Qty, pos.EntrySpread*100, holdTime.Seconds())
						}
					}
				}

			case <-ctx.Done():
				return
			}
		}
	}()

	wg.Wait()
}

func runDemoMode(ctx context.Context, ad *ui.ArbitrageDashboard, coins []string) {
	// Generate sample arbitrage data for demonstration
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// Send sample data for each coin
			for _, coin := range coins {
				// Generate random but realistic arbitrage data
				basePrice := 100.0 + math.Sin(float64(time.Now().UnixNano()%1000000000)/1000000000*2*math.Pi)*50
				spread := 0.5 + math.Sin(float64(time.Now().UnixNano()%2000000000)/2000000000*2*math.Pi)*0.3
				profit := spread * 0.8

				ad.SendCoinData(ui.CoinData{
					Symbol:       coin,
					BuyExchange:  "Bybit",
					BuyPrice:     basePrice - spread/2,
					SellExchange: "KuCoin",
					SellPrice:    basePrice + spread/2,
					Profit:       profit,
					Spread:       spread,
					Timestamp:    time.Now(),
				})

				time.Sleep(50 * time.Millisecond)
			}
		case <-ctx.Done():
			return
		}
	}
}

// logAccountBalances authenticates with each configured exchange and logs
// non-zero account balances, so real credential validity can be confirmed.
// KuCoin is skipped (blocked by network firewall).
func logAccountBalances(cfg *config.Config) {

	if cfg.HasBybitCredentials() {
		balances, err := bybit.FetchBalances(cfg.Bybit.APIKey, cfg.Bybit.APISecret, cfg.Bybit.Testnet)
		if err != nil {
			log.Printf("[WARNING] Failed to fetch Bybit balance: %v", err)
		} else {
			log.Println("[BALANCE] Bybit account:")
			for _, b := range balances {
				if b.Wallet != "0" {
					log.Printf("  %s: wallet=%s available=%s", b.Coin, b.Wallet, b.Available)
				}
			}
		}
	}

	if cfg.HasBingXCredentials() {
		balances, err := bingx.FetchBalances(cfg.BingX.APIKey, cfg.BingX.APISecret)
		if err != nil {
			log.Printf("[WARNING] Failed to fetch BingX spot balance: %v", err)
		} else {
			log.Println("[BALANCE] BingX spot account:")
			for _, b := range balances {
				if b.Free != "0" || b.Locked != "0" {
					log.Printf("  %s: free=%s locked=%s", b.Asset, b.Free, b.Locked)
				}
			}
		}

		futuresBalances, err := bingx.FetchFuturesBalances(cfg.BingX.APIKey, cfg.BingX.APISecret)
		if err != nil {
			log.Printf("[WARNING] Failed to fetch BingX futures balance: %v", err)
		} else {
			log.Println("[BALANCE] BingX futures account:")
			for _, b := range futuresBalances {
				log.Printf("  %s: balance=%s equity=%s availableMargin=%s", b.Asset, b.Balance, b.Equity, b.AvailableMargin)
			}
		}
	}
}

// fetchBaseCapital sums real USDT balances (Bybit wallet + BingX futures) to
// use as the reference account size for strategy position sizing. Falls back
// to a conservative default if balances can't be fetched.
func fetchBaseCapital(cfg *config.Config) float64 {
	const fallback = 100.0
	total := 0.0
	found := false

	if cfg.HasBybitCredentials() {
		if balances, err := bybit.FetchBalances(cfg.Bybit.APIKey, cfg.Bybit.APISecret, cfg.Bybit.Testnet); err == nil {
			for _, b := range balances {
				if b.Coin == "USDT" {
					if v, err := strconv.ParseFloat(b.Wallet, 64); err == nil {
						total += v
						found = true
					}
				}
			}
		}
	}

	if cfg.HasBingXCredentials() {
		if balances, err := bingx.FetchFuturesBalances(cfg.BingX.APIKey, cfg.BingX.APISecret); err == nil {
			for _, b := range balances {
				if b.Asset == "USDT" {
					if v, err := strconv.ParseFloat(b.Balance, 64); err == nil {
						total += v
						found = true
					}
				}
			}
		}
	}

	if !found || total <= 0 {
		log.Printf("[WARNING] Could not determine real balances, using fallback base capital of $%.2f", fallback)
		return fallback
	}
	return total
}

// reconcileExistingPositions scans both exchanges for currently open
// positions and re-adopts any valid delta-neutral pair (a symbol open long
// on one exchange and short on the other) into the engine's in-memory
// position map. Without this, restarting the process (e.g. to deploy a
// fix) leaves any position opened by the previous process instance
// permanently untracked: the exchanges keep it open for real, but a fresh
// engine has no memory of it and will never add to or close it again.
// Symbols open on only one exchange (no hedge) or with same-direction
// positions on both (not a valid pair) are logged for manual review and
// deliberately NOT adopted, since there's no correct way to auto-manage
// them as a delta-neutral trade.
func reconcileExistingPositions(cfg *config.Config, engine *strategy.Engine) {
	if !cfg.HasBybitCredentials() || !cfg.HasBingXCredentials() {
		return
	}

	bybitPositions, err := bybit.FetchOpenPositions(cfg.Bybit.APIKey, cfg.Bybit.APISecret, cfg.Bybit.Testnet)
	if err != nil {
		log.Printf("[RECONCILE] failed to fetch Bybit open positions: %v - existing positions (if any) will NOT be adopted", err)
		return
	}
	bingxPositions, err := bingx.FetchOpenPositions(cfg.BingX.APIKey, cfg.BingX.APISecret)
	if err != nil {
		log.Printf("[RECONCILE] failed to fetch BingX open positions: %v - existing positions (if any) will NOT be adopted", err)
		return
	}

	bybitByCoin := make(map[string]bybit.OpenPosition, len(bybitPositions))
	for _, p := range bybitPositions {
		bybitByCoin[p.Coin] = p
	}
	bingxByCoin := make(map[string]bingx.OpenPosition, len(bingxPositions))
	for _, p := range bingxPositions {
		bingxByCoin[p.Coin] = p
	}

	if len(bybitByCoin) == 0 && len(bingxByCoin) == 0 {
		log.Println("[RECONCILE] no open positions found on either exchange")
		return
	}

	adopted := 0
	for coin, bp := range bybitByCoin {
		xp, ok := bingxByCoin[coin]
		if !ok {
			log.Printf("[RECONCILE] %s: open on Bybit only (side=%s size=%.6f) - no BingX hedge found, NOT adopting; needs manual review", coin, bp.Side, bp.Size)
			continue
		}

		var longExchange, shortExchange string
		var longPx, shortPx float64
		switch {
		case bp.Side == "Buy" && xp.Side == "SHORT":
			longExchange, longPx = "Bybit", bp.AvgPrice
			shortExchange, shortPx = "BingX", xp.AvgPrice
		case bp.Side == "Sell" && xp.Side == "LONG":
			longExchange, longPx = "BingX", xp.AvgPrice
			shortExchange, shortPx = "Bybit", bp.AvgPrice
		default:
			log.Printf("[RECONCILE] %s: Bybit side=%s BingX side=%s - not a valid delta-neutral pair, NOT adopting; needs manual review", coin, bp.Side, xp.Side)
			continue
		}

		qty := bp.Size
		if xp.Size < qty {
			qty = xp.Size
		}
		if math.Abs(bp.Size-xp.Size) > 1e-9 {
			log.Printf("[RECONCILE] %s: leg size mismatch (Bybit=%.6f BingX=%.6f) - adopting matched qty=%.6f, excess left untouched on the larger leg", coin, bp.Size, xp.Size, qty)
		}

		engine.AdoptExistingPosition(coin, longExchange, longPx, shortExchange, shortPx, qty)
		adopted++
	}

	for coin, xp := range bingxByCoin {
		if _, ok := bybitByCoin[coin]; !ok {
			log.Printf("[RECONCILE] %s: open on BingX only (side=%s size=%.6f) - no Bybit hedge found, NOT adopting; needs manual review", coin, xp.Side, xp.Size)
		}
	}

	log.Printf("[RECONCILE] adopted %d existing paired position(s) from prior process state", adopted)
}

// excludedSymbols lists coins deliberately kept out of arbitrage monitoring,
// e.g. because live testing showed a pattern of rapid stop-loss losses
// (low liquidity / erratic spread causing false-positive entries that
// immediately reverse). Add symbols here as problems are identified.
var excludedSymbols = map[string]struct{}{
	"BEAT": {}, // 4/4 live stop-losses within seconds of entry on 2026-08-17
}

// discoverCommonFuturesSymbols fetches all tradable USDT-margined perpetual
// futures symbols from Bybit and BingX and returns only the symbols listed on
// both exchanges, excluding any in excludedSymbols. Falls back to a small
// fixed list if either lookup fails.
func discoverCommonFuturesSymbols(cfg *config.Config) []string {
	fallback := []string{"SOL", "ATOM", "BTC", "APT", "ETH"}

	bybitSymbols, err := bybit.FetchFuturesSymbols(cfg.Bybit.Testnet)
	if err != nil {
		log.Printf("[WARNING] Failed to fetch Bybit futures symbols: %v", err)
		return fallback
	}

	bingxSymbols, err := bingx.FetchFuturesSymbols()
	if err != nil {
		log.Printf("[WARNING] Failed to fetch BingX futures symbols: %v", err)
		return fallback
	}

	bingxSet := make(map[string]struct{}, len(bingxSymbols))
	for _, s := range bingxSymbols {
		bingxSet[s] = struct{}{}
	}

	var common []string
	var excludedCount int
	for _, s := range bybitSymbols {
		if _, ok := bingxSet[s]; !ok {
			continue
		}
		if _, excluded := excludedSymbols[s]; excluded {
			excludedCount++
			continue
		}
		common = append(common, s)
	}

	if len(common) == 0 {
		log.Println("[WARNING] No common futures symbols found between Bybit and BingX, using fallback list")
		return fallback
	}

	if excludedCount > 0 {
		log.Printf("[INFO] Excluded %d symbol(s) from monitoring (see excludedSymbols)", excludedCount)
	}
	log.Printf("[INFO] Monitoring %d futures symbols common to Bybit and BingX", len(common))
	return common
}

func main() {
	// Load configuration from environment variables
	cfg := config.LoadConfig()

	// Discover the full set of USDT-margined futures symbols common to both
	// exchanges. Falls back to a small fixed list if the lookup fails.
	coins := discoverCommonFuturesSymbols(cfg)

	// Log configuration status (KuCoin ignored: blocked by network firewall)
	if cfg.HasBybitCredentials() {
		log.Println("[INFO] Bybit credentials found")
	}
	if cfg.HasBingXCredentials() {
		log.Println("[INFO] BingX credentials found")
	}
	if cfg.HasHyperliquidCredentials() {
		log.Println("[INFO] Hyperliquid credentials found")
	}

	// Authenticate with each exchange and print account balances
	logAccountBalances(cfg)

	// Build the arbitrage strategy engine: max 3 concurrent pairs, enter at
	// 0.5% divergence, 10x leverage on both exchanges. Exit books the FULL
	// (100%) available profit: the position only closes once the spread
	// fully converges - either the cheap/expensive exchanges flip (crossed
	// zero) or divergence stalls at the 4% near-zero floor - so the close
	// decision fires before the spread can swing back against the position.
	// Sizing is 10% of the fetched real account capital per leg (notional
	// exposure; leverage only affects margin required, not position size).
	// No stop-loss: if a position hasn't converged and divergence widens
	// further past the last entry/add, the engine averages in another
	// same-size fill instead of force-closing, up to maxAdds times per
	// symbol. This assumes eventual convergence and can commit up to
	// (maxAdds+1)x the base per-trade notional to a single symbol.
	const leverage = 10
	const maxAdds = 5
	baseCapital := fetchBaseCapital(cfg)

	// Real order placement requires the explicit LIVE_TRADING=true safety
	// switch, in addition to both exchanges' credentials being configured.
	// Without it, the engine stays dry-run (logs only, no real orders).
	var liveTrader *trader.LiveTrader
	if cfg.EnableLiveTrading && cfg.HasBybitCredentials() && cfg.HasBingXCredentials() {
		liveTrader = trader.NewLiveTrader(cfg.Bybit.APIKey, cfg.Bybit.APISecret, cfg.Bybit.Testnet, cfg.BingX.APIKey, cfg.BingX.APISecret, leverage)
		log.Println("[WARNING] LIVE TRADING ENABLED - real orders will be placed on Bybit and BingX using real funds")
	} else if cfg.EnableLiveTrading {
		log.Println("[WARNING] LIVE_TRADING=true but Bybit/BingX credentials are missing - falling back to dry-run")
	}

	var engine *strategy.Engine
	if liveTrader != nil {
		engine = strategy.NewEngine(3, 0.5, 0.04, baseCapital, 0.10, leverage, maxAdds, liveTrader)
		log.Printf("[INFO] LIVE strategy engine ready: baseCapital=$%.2f perTrade=$%.2f maxPositions=3 leverage=%dx maxAdds=%d (no stop-loss) minSpreadThreshold=4%%", baseCapital, baseCapital*0.10, leverage, maxAdds)
		reconcileExistingPositions(cfg, engine)
	} else {
		engine = strategy.NewEngine(3, 0.5, 0.04, baseCapital, 0.10, leverage, maxAdds, nil)
		log.Printf("[INFO] Dry-run strategy engine ready: baseCapital=$%.2f perTrade=$%.2f maxPositions=3 leverage=%dx maxAdds=%d (no stop-loss)", baseCapital, baseCapital*0.10, leverage, maxAdds)
	}

	// Create a context that can be canceled
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Handle graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		log.Println("Shutting down gracefully...")
		cancel()
	}()

	// Create Arbitrage Dashboard
	ad := ui.NewArbitrageDashboard(coins)

	// Initialize widgets
	if err := ad.InitWidgets(); err != nil {
		log.Fatalf("Failed to initialize widgets: %v", err)
	}

	// Start update listener
	ad.StartUpdateListener(ctx)

	// Run arbitrage monitoring in parallel with terminal dashboard
	go runArbitrageMonitoring(ctx, ad, coins, cfg, engine)

	// Run the terminal dashboard
	if err := ui.RunDashboard(ctx, ad); err != nil {
		log.Fatalf("Failed to run dashboard: %v", err)
	}

	// Keep the program running until the context is canceled
	<-ctx.Done()
	log.Println("Program exited gracefully.")
}
