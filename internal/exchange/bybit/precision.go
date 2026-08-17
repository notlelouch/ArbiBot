// internal/exchange/bybit/precision.go
package bybit

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// SymbolPrecision holds the order-quantity and price constraints Bybit
// enforces per linear-perpetual symbol. Orders that don't conform (wrong
// decimal step, or below the exchange minimum) are rejected with
// "Qty invalid" / "Price invalid" (retCode 10001).
type SymbolPrecision struct {
	QtyStep     float64
	MinOrderQty float64
	TickSize    float64
}

type instrumentPrecisionResponse struct {
	RetCode int    `json:"retCode"`
	RetMsg  string `json:"retMsg"`
	Result  struct {
		List []struct {
			Symbol        string `json:"symbol"`
			LotSizeFilter struct {
				QtyStep     string `json:"qtyStep"`
				MinOrderQty string `json:"minOrderQty"`
			} `json:"lotSizeFilter"`
			PriceFilter struct {
				TickSize string `json:"tickSize"`
			} `json:"priceFilter"`
		} `json:"list"`
	} `json:"result"`
}

var (
	precisionCacheMu sync.Mutex
	precisionCache   = make(map[string]SymbolPrecision) // key: "symbol:testnet"
)

// FetchSymbolPrecision returns (and caches) the qty step, minimum order qty,
// and price tick size Bybit requires for a given coin's USDT linear
// perpetual. coin is the base coin, e.g. "BTC" (symbol becomes "BTCUSDT").
func FetchSymbolPrecision(coin string, testnet bool) (SymbolPrecision, error) {
	symbol := coin + "USDT"
	cacheKey := symbol
	if testnet {
		cacheKey += ":testnet"
	}

	precisionCacheMu.Lock()
	if p, ok := precisionCache[cacheKey]; ok {
		precisionCacheMu.Unlock()
		return p, nil
	}
	precisionCacheMu.Unlock()

	url := baseURL(testnet) + "/v5/market/instruments-info?category=linear&symbol=" + symbol
	resp, err := http.Get(url)
	if err != nil {
		return SymbolPrecision{}, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return SymbolPrecision{}, err
	}

	var instResp instrumentPrecisionResponse
	if err := json.Unmarshal(body, &instResp); err != nil {
		return SymbolPrecision{}, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if instResp.RetCode != 0 {
		return SymbolPrecision{}, fmt.Errorf("Bybit API error %d: %s", instResp.RetCode, instResp.RetMsg)
	}
	if len(instResp.Result.List) == 0 {
		return SymbolPrecision{}, fmt.Errorf("no instrument info returned for symbol %s", symbol)
	}

	inst := instResp.Result.List[0]
	qtyStep, err := strconv.ParseFloat(inst.LotSizeFilter.QtyStep, 64)
	if err != nil {
		return SymbolPrecision{}, fmt.Errorf("failed to parse qtyStep %q: %w", inst.LotSizeFilter.QtyStep, err)
	}
	minOrderQty, err := strconv.ParseFloat(inst.LotSizeFilter.MinOrderQty, 64)
	if err != nil {
		return SymbolPrecision{}, fmt.Errorf("failed to parse minOrderQty %q: %w", inst.LotSizeFilter.MinOrderQty, err)
	}
	tickSize, err := strconv.ParseFloat(inst.PriceFilter.TickSize, 64)
	if err != nil {
		return SymbolPrecision{}, fmt.Errorf("failed to parse tickSize %q: %w", inst.PriceFilter.TickSize, err)
	}

	precision := SymbolPrecision{QtyStep: qtyStep, MinOrderQty: minOrderQty, TickSize: tickSize}

	precisionCacheMu.Lock()
	precisionCache[cacheKey] = precision
	precisionCacheMu.Unlock()

	return precision, nil
}

// decimalsForStep returns how many decimal places are needed to represent
// step exactly (e.g. 0.001 -> 3, 1 -> 0), so quantities/prices can be
// formatted without trailing-precision artifacts that Bybit would reject.
func decimalsForStep(step float64) int {
	s := strconv.FormatFloat(step, 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return len(s) - i - 1
	}
	return 0
}

// roundDownToStep rounds value down to the nearest multiple of step
// (Bybit rejects quantities/prices that aren't exact multiples of the
// exchange-defined step size).
func roundDownToStep(value, step float64) float64 {
	if step <= 0 {
		return value
	}
	return math.Floor(value/step) * step
}

// FormatQty rounds qty down to Bybit's required qtyStep for the symbol and
// formats it with the exact number of decimals Bybit expects. Returns an
// error if the rounded quantity falls below the exchange's minimum order
// quantity, so callers can fail fast instead of sending a doomed order.
func FormatQty(coin string, qty float64, testnet bool) (string, error) {
	p, err := FetchSymbolPrecision(coin, testnet)
	if err != nil {
		return "", err
	}
	rounded := roundDownToStep(qty, p.QtyStep)
	if rounded < p.MinOrderQty {
		return "", fmt.Errorf("qty %.8f (rounded %.8f) below Bybit minOrderQty %.8f for %sUSDT", qty, rounded, p.MinOrderQty, coin)
	}
	return strconv.FormatFloat(rounded, 'f', decimalsForStep(p.QtyStep), 64), nil
}

// FormatPrice rounds price to Bybit's required tickSize for the symbol and
// formats it with the exact number of decimals Bybit expects.
func FormatPrice(coin string, price float64, testnet bool) (string, error) {
	p, err := FetchSymbolPrecision(coin, testnet)
	if err != nil {
		return "", err
	}
	rounded := roundDownToStep(price, p.TickSize)
	if rounded <= 0 {
		rounded = price // fall back rather than submit a zero price
	}
	return strconv.FormatFloat(rounded, 'f', decimalsForStep(p.TickSize), 64), nil
}
