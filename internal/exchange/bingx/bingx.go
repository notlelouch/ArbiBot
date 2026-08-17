// internal/exchange/bingx/bingx.go
package bingx

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"notlelouch/ArbiBot/internal/exchange"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const wsURL = "wss://open-api-swap.bingx.com/swap-market"

type BingXWS struct {
	conn       *websocket.Conn
	orderBooks map[string]*struct {
		timeStamp time.Time
		book      exchange.OrderBook
	}
	mu sync.RWMutex
}

// BingX subscription request. dataType uses the "<symbol>@depth<level>" format.
type bingxSubscriptionMessage struct {
	ID      string `json:"id"`
	ReqType string `json:"reqType"`
	DataType string `json:"dataType"`
}

// bingxDepthResponse is the shape of depth push messages after gzip decompression.
type bingxDepthResponse struct {
	Code     int    `json:"code"`
	DataType string `json:"dataType"`
	Data     struct {
		Bids [][]string `json:"bids"` // [price, size]
		Asks [][]string `json:"asks"` // [price, size]
	} `json:"data"`
}

func NewBingXWS() *BingXWS {
	return &BingXWS{
		orderBooks: make(map[string]*struct {
			timeStamp time.Time
			book      exchange.OrderBook
		}),
	}
}

func (b *BingXWS) Connect(ctx context.Context) error {
	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
	}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return fmt.Errorf("websocket connection failed: %w", err)
	}
	b.conn = conn
	go b.handleMessages(ctx)
	return nil
}

func (b *BingXWS) SubscribeToOrderBook(coin string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	// BingX uses a hyphenated symbol like "BTC-USDT" for perpetual futures trading.
	symbol := fmt.Sprintf("%s-USDT", coin)
	subscription := bingxSubscriptionMessage{
		ID:       fmt.Sprintf("arbibot-%s-depth", symbol),
		ReqType:  "sub",
		DataType: fmt.Sprintf("%s@depth20", symbol),
	}
	return b.conn.WriteJSON(subscription)
}

func (b *BingXWS) GetOrderBook(coin string) (exchange.OrderBook, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	orderBookData, exists := b.orderBooks[coin]
	if !exists {
		return exchange.OrderBook{}, fmt.Errorf("no order book for %s", coin)
	}

	// Check if data is stale (older than 2 seconds)
	if time.Since(orderBookData.timeStamp) > 2000*time.Millisecond {
		return exchange.OrderBook{}, fmt.Errorf("stale order book for %s", coin)
	}
	return orderBookData.book, nil
}

func (b *BingXWS) handleMessages(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
			_, message, err := b.conn.ReadMessage()
			if err != nil {
				log.Printf("[BingX] read error: %v", err)
				return
			}

			// BingX pushes gzip-compressed payloads for both data and "Ping" keepalives.
			payload, err := decompress(message)
			if err != nil {
				continue
			}

			if strings.Contains(payload, "Ping") {
				if err := b.conn.WriteMessage(websocket.TextMessage, []byte("Pong")); err != nil {
					log.Printf("[BingX] failed to send Pong: %v", err)
				}
				continue
			}

			var response bingxDepthResponse
			if err := json.Unmarshal([]byte(payload), &response); err != nil {
				continue
			}

			if response.DataType == "" {
				continue
			}

			coin := extractCoinFromDataType(response.DataType)

			var bids []exchange.Order
			for _, level := range response.Data.Bids {
				if len(level) < 2 {
					continue
				}
				price, _ := strconv.ParseFloat(level[0], 64)
				amount, _ := strconv.ParseFloat(level[1], 64)
				bids = append(bids, exchange.Order{
					Exchange: "BingX",
					Price:    price,
					Amount:   amount,
				})
			}

			var asks []exchange.Order
			for _, level := range response.Data.Asks {
				if len(level) < 2 {
					continue
				}
				price, _ := strconv.ParseFloat(level[0], 64)
				amount, _ := strconv.ParseFloat(level[1], 64)
				asks = append(asks, exchange.Order{
					Exchange: "BingX",
					Price:    price,
					Amount:   amount,
				})
			}

			if len(bids) == 0 && len(asks) == 0 {
				continue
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

// decompress gunzips a BingX websocket frame into its raw text payload.
func decompress(message []byte) (string, error) {
	reader, err := gzip.NewReader(bytes.NewReader(message))
	if err != nil {
		return "", err
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// extractCoinFromDataType parses "BTC-USDT@depth20" -> "BTC".
func extractCoinFromDataType(dataType string) string {
	symbol := strings.SplitN(dataType, "@", 2)[0]
	return strings.TrimSuffix(symbol, "-USDT")
}
