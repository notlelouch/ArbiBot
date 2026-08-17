// internal/exchange/bingx/precision.go
package bingx

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"sync"
)

// ContractPrecision holds the order-quantity and price constraints BingX
// enforces per USDT-M perpetual futures symbol. Orders that don't conform
// (wrong decimal precision, or below the exchange minimum) are rejected.
type ContractPrecision struct {
	QuantityPrecision int
	PricePrecision    int
	TradeMinQuantity  float64
}

type contractPrecisionResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data []struct {
		Symbol            string  `json:"symbol"`
		QuantityPrecision int     `json:"quantityPrecision"`
		PricePrecision    int     `json:"pricePrecision"`
		TradeMinQuantity  float64 `json:"tradeMinQuantity"`
	} `json:"data"`
}

var (
	precisionCacheMu sync.Mutex
	precisionCache   map[string]ContractPrecision // key: "COIN-USDT"
)

// FetchContractPrecision returns (and caches) the quantity/price decimal
// precision and minimum tradeable quantity BingX requires for a given
// coin's USDT-M perpetual futures contract. coin is the base coin, e.g.
// "BTC" (symbol becomes "BTC-USDT"). The full contracts list is fetched
// once and cached, since BingX has no per-symbol lookup endpoint.
func FetchContractPrecision(coin string) (ContractPrecision, error) {
	symbol := coin + "-USDT"

	precisionCacheMu.Lock()
	if precisionCache != nil {
		if p, ok := precisionCache[symbol]; ok {
			precisionCacheMu.Unlock()
			return p, nil
		}
		precisionCacheMu.Unlock()
		return ContractPrecision{}, fmt.Errorf("no contract precision found for symbol %s", symbol)
	}
	precisionCacheMu.Unlock()

	resp, err := http.Get(restBaseURL + "/openApi/swap/v2/quote/contracts")
	if err != nil {
		return ContractPrecision{}, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return ContractPrecision{}, err
	}

	var cResp contractPrecisionResponse
	if err := json.Unmarshal(body, &cResp); err != nil {
		return ContractPrecision{}, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if cResp.Code != 0 {
		return ContractPrecision{}, fmt.Errorf("BingX API error %d: %s", cResp.Code, cResp.Msg)
	}

	cache := make(map[string]ContractPrecision, len(cResp.Data))
	for _, c := range cResp.Data {
		cache[c.Symbol] = ContractPrecision{
			QuantityPrecision: c.QuantityPrecision,
			PricePrecision:    c.PricePrecision,
			TradeMinQuantity:  c.TradeMinQuantity,
		}
	}

	precisionCacheMu.Lock()
	precisionCache = cache
	precisionCacheMu.Unlock()

	p, ok := cache[symbol]
	if !ok {
		return ContractPrecision{}, fmt.Errorf("no contract precision found for symbol %s", symbol)
	}
	return p, nil
}

// roundDown truncates value to the given number of decimal places (BingX
// rejects quantities/prices with more decimals than the contract allows).
func roundDown(value float64, decimals int) float64 {
	mult := math.Pow(10, float64(decimals))
	return math.Floor(value*mult) / mult
}

// FormatQty rounds qty down to the coin's required quantityPrecision and
// formats it accordingly. Returns an error if the rounded quantity falls
// below BingX's tradeMinQuantity, so callers can fail fast instead of
// sending a doomed order.
func FormatQty(coin string, qty float64) (string, error) {
	p, err := FetchContractPrecision(coin)
	if err != nil {
		return "", err
	}
	rounded := roundDown(qty, p.QuantityPrecision)
	if rounded < p.TradeMinQuantity {
		return "", fmt.Errorf("qty %.8f (rounded %.8f) below BingX tradeMinQuantity %.8f for %s-USDT", qty, rounded, p.TradeMinQuantity, coin)
	}
	return strconv.FormatFloat(rounded, 'f', p.QuantityPrecision, 64), nil
}

// FormatPrice rounds price down to the coin's required pricePrecision and
// formats it accordingly.
func FormatPrice(coin string, price float64) (string, error) {
	p, err := FetchContractPrecision(coin)
	if err != nil {
		return "", err
	}
	rounded := roundDown(price, p.PricePrecision)
	if rounded <= 0 {
		rounded = price
	}
	return strconv.FormatFloat(rounded, 'f', p.PricePrecision, 64), nil
}
