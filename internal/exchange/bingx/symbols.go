// internal/exchange/bingx/symbols.go
package bingx

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type contractsResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data []struct {
		Symbol string `json:"symbol"`
		Status int    `json:"status"`
	} `json:"data"`
}

// FetchFuturesSymbols returns the base coin names (e.g. "BTC") of all tradable
// USDT-margined perpetual futures contracts on BingX.
func FetchFuturesSymbols() ([]string, error) {
	resp, err := http.Get(restBaseURL + "/openApi/swap/v2/quote/contracts")
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var cResp contractsResponse
	if err := json.Unmarshal(body, &cResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if cResp.Code != 0 {
		return nil, fmt.Errorf("BingX API error %d: %s", cResp.Code, cResp.Msg)
	}

	coins := make([]string, 0, len(cResp.Data))
	for _, c := range cResp.Data {
		if c.Status == 1 && strings.HasSuffix(c.Symbol, "-USDT") {
			coins = append(coins, strings.TrimSuffix(c.Symbol, "-USDT"))
		}
	}
	return coins, nil
}
