// internal/exchange/bybit/symbols.go
package bybit

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type instrumentsResponse struct {
	RetCode int    `json:"retCode"`
	RetMsg  string `json:"retMsg"`
	Result  struct {
		List []struct {
			Symbol    string `json:"symbol"`
			BaseCoin  string `json:"baseCoin"`
			QuoteCoin string `json:"quoteCoin"`
			Status    string `json:"status"`
		} `json:"list"`
	} `json:"result"`
}

// FetchFuturesSymbols returns the base coin names (e.g. "BTC") of all tradable
// USDT-margined linear perpetual futures on Bybit.
func FetchFuturesSymbols(testnet bool) ([]string, error) {
	baseURL := "https://api.bybit.com"
	if testnet {
		baseURL = "https://api-testnet.bybit.com"
	}

	resp, err := http.Get(baseURL + "/v5/market/instruments-info?category=linear")
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var instResp instrumentsResponse
	if err := json.Unmarshal(body, &instResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if instResp.RetCode != 0 {
		return nil, fmt.Errorf("Bybit API error %d: %s", instResp.RetCode, instResp.RetMsg)
	}

	coins := make([]string, 0, len(instResp.Result.List))
	for _, inst := range instResp.Result.List {
		if strings.EqualFold(inst.QuoteCoin, "USDT") && strings.EqualFold(inst.Status, "Trading") {
			coins = append(coins, inst.BaseCoin)
		}
	}
	return coins, nil
}
