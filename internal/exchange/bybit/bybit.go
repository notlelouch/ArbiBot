// internal/exchange/bybit/bybit.go
package bybit

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"notlelouch/ArbiBot/internal/exchange"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type BybitWS struct {
	conn       *websocket.Conn
	orderBooks map[string]*struct {
		timeStamp time.Time
		book      exchange.OrderBook
	}
	url string
	mu  sync.RWMutex
}

// Bybit WebSocket message structures
type BybitSubscriptionMessage struct {
	Op   string   `json:"op"`
	Args []string `json:"args"`
}

type BybitWsResponse struct {
	Topic string      `json:"topic"`
	Type  string      `json:"type"`
	Data  BybitData   `json:"data"`
	Ts    int64       `json:"ts"`
}

type BybitData struct {
	Symbol string        `json:"s"`
	Bids   []interface{} `json:"b"` // Array of [price, size]
	Asks   []interface{} `json:"a"` // Array of [price, size]
}

func NewBybitWS(testnet bool) *BybitWS {
	// linear = USDT-margined perpetual futures market
	url := "wss://stream.bybit.com/v5/public/linear"
	if testnet {
		url = "wss://stream-testnet.bybit.com/v5/public/linear"
	}
	return &BybitWS{
		url: url,
		orderBooks: make(map[string]*struct {
			timeStamp time.Time
			book      exchange.OrderBook
		}),
	}
}

func (b *BybitWS) Connect(ctx context.Context) error {
	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
	}
	conn, _, err := dialer.DialContext(ctx, b.url, nil)
	if err != nil {
		return fmt.Errorf("websocket connection failed: %w", err)
	}
	b.conn = conn
	go b.handleMessages(ctx)
	return nil
}

func (b *BybitWS) SubscribeToOrderBook(coin string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	// Bybit uses format like "SOLUSDT" for futures trading
	symbol := coin + "USDT"
	subscription := BybitSubscriptionMessage{
		Op: "subscribe",
		Args: []string{
			fmt.Sprintf("orderbook.50.%s", symbol),
		},
	}
	return b.conn.WriteJSON(subscription)
}

func (b *BybitWS) GetOrderBook(coin string) (exchange.OrderBook, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	orderBookData, exists := b.orderBooks[coin]
	if !exists {
		return exchange.OrderBook{}, fmt.Errorf("no order book for %s", coin)
	}

	// Check if data is stale (older than 5 seconds)
	if time.Since(orderBookData.timeStamp) > 2000*time.Millisecond {
		return exchange.OrderBook{}, fmt.Errorf("stale order book for %s", coin)
	}
	return orderBookData.book, nil
}

func (b *BybitWS) handleMessages(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
			_, message, err := b.conn.ReadMessage()
			if err != nil {
				log.Printf("[Bybit] read error: %v", err)
				return
			}

			var response BybitWsResponse
			if err := json.Unmarshal(message, &response); err != nil {
				// Skip non-data messages (subscription confirmations, etc.)
				continue
			}

			if response.Data.Symbol == "" {
				continue
			}

			// Extract coin name from symbol (e.g., "SOLUSDT" -> "SOL")
			coin := extractCoinFromSymbol(response.Data.Symbol)

			// Parse bids and asks
			var bids []exchange.Order
			for _, bid := range response.Data.Bids {
				if bidArray, ok := bid.([]interface{}); ok && len(bidArray) >= 2 {
					price, _ := strconv.ParseFloat(fmt.Sprintf("%v", bidArray[0]), 64)
					amount, _ := strconv.ParseFloat(fmt.Sprintf("%v", bidArray[1]), 64)
					bids = append(bids, exchange.Order{
						Exchange: "Bybit",
						Price:    price,
						Amount:   amount,
					})
				}
			}

			var asks []exchange.Order
			for _, ask := range response.Data.Asks {
				if askArray, ok := ask.([]interface{}); ok && len(askArray) >= 2 {
					price, _ := strconv.ParseFloat(fmt.Sprintf("%v", askArray[0]), 64)
					amount, _ := strconv.ParseFloat(fmt.Sprintf("%v", askArray[1]), 64)
					asks = append(asks, exchange.Order{
						Exchange: "Bybit",
						Price:    price,
						Amount:   amount,
					})
				}
			}

			b.mu.Lock()
			b.orderBooks[coin] = &struct {
				timeStamp time.Time
				book      exchange.OrderBook
			}{
				timeStamp: time.Now(),
				book: exchange.OrderBook{
					Bids: bids,
					Asks: asks,
				},
			}
			b.mu.Unlock()
		}
	}
}

func extractCoinFromSymbol(symbol string) string {
	// Remove "USDT" suffix to get coin name
	if len(symbol) > 4 && symbol[len(symbol)-4:] == "USDT" {
		return symbol[:len(symbol)-4]
	}
	return symbol
}
