// internal/exchange/bingx/account.go
package bingx

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const restBaseURL = "https://open-api.bingx.com"

type AccountBalance struct {
	Asset  string
	Free   string
	Locked string
}

type bingxBalanceResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		Balances []struct {
			Asset  string `json:"asset"`
			Free   string `json:"free"`
			Locked string `json:"locked"`
		} `json:"balances"`
	} `json:"data"`
}

type FuturesBalance struct {
	Asset           string
	Balance         string
	Equity          string
	AvailableMargin string
}

type bingxFuturesBalanceResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		Balance struct {
			Asset           string `json:"asset"`
			Balance         string `json:"balance"`
			Equity          string `json:"equity"`
			AvailableMargin string `json:"availableMargin"`
		} `json:"balance"`
	} `json:"data"`
}

// FetchFuturesBalances retrieves USDT-M perpetual futures balance using BingX's signed REST API.
func FetchFuturesBalances(apiKey, apiSecret string) ([]FuturesBalance, error) {
	endpoint := "/openApi/swap/v2/user/balance"
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)

	query := buildSignedQuery(map[string]string{"timestamp": timestamp}, apiSecret)

	req, err := http.NewRequest("GET", restBaseURL+endpoint+"?"+query, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-BX-APIKEY", apiKey)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var balResp bingxFuturesBalanceResponse
	if err := json.Unmarshal(body, &balResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if balResp.Code != 0 {
		return nil, fmt.Errorf("BingX API error %d: %s", balResp.Code, balResp.Msg)
	}

	b := balResp.Data.Balance
	if b.Asset == "" {
		return nil, nil
	}
	return []FuturesBalance{{
		Asset:           b.Asset,
		Balance:         b.Balance,
		Equity:          b.Equity,
		AvailableMargin: b.AvailableMargin,
	}}, nil
}

// FetchBalances retrieves spot account balances using BingX's signed REST API.
func FetchBalances(apiKey, apiSecret string) ([]AccountBalance, error) {
	endpoint := "/openApi/spot/v1/account/balance"
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)

	query := buildSignedQuery(map[string]string{"timestamp": timestamp}, apiSecret)

	req, err := http.NewRequest("GET", restBaseURL+endpoint+"?"+query, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-BX-APIKEY", apiKey)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var balResp bingxBalanceResponse
	if err := json.Unmarshal(body, &balResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if balResp.Code != 0 {
		return nil, fmt.Errorf("BingX API error %d: %s", balResp.Code, balResp.Msg)
	}

	balances := make([]AccountBalance, 0, len(balResp.Data.Balances))
	for _, b := range balResp.Data.Balances {
		balances = append(balances, AccountBalance{
			Asset:  b.Asset,
			Free:   b.Free,
			Locked: b.Locked,
		})
	}
	return balances, nil
}

// buildSignedQuery builds a query string sorted by key with an appended HMAC-SHA256 signature.
func buildSignedQuery(params map[string]string, secret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+params[k])
	}
	query := strings.Join(pairs, "&")

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(query))
	signature := hex.EncodeToString(mac.Sum(nil))

	return query + "&signature=" + signature
}

// OpenPosition is a currently open BingX USDT-M perpetual futures position.
type OpenPosition struct {
	Coin     string  // base coin, e.g. "BTC" (symbol "BTC-USDT" with the "-USDT" suffix stripped)
	Side     string  // "LONG" or "SHORT"
	Size     float64 // position size in base-coin units
	AvgPrice float64 // exchange-reported average entry price
}

type positionsResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data []struct {
		Symbol       string `json:"symbol"`
		PositionSide string `json:"positionSide"`
		PositionAmt  string `json:"positionAmt"`
		AvgPrice     string `json:"avgPrice"`
	} `json:"data"`
}

// FetchOpenPositions returns all currently open USDT-M perpetual futures
// positions across every symbol. Used at startup to reconcile the engine's
// in-memory position map against what's actually open on the exchange (e.g.
// positions left over from a previous process instance that a restart would
// otherwise silently orphan).
func FetchOpenPositions(apiKey, apiSecret string) ([]OpenPosition, error) {
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	query := buildSignedQuery(map[string]string{"timestamp": timestamp}, apiSecret)

	req, err := http.NewRequest("GET", restBaseURL+"/openApi/swap/v2/user/positions?"+query, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-BX-APIKEY", apiKey)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var posResp positionsResponse
	if err := json.Unmarshal(body, &posResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if posResp.Code != 0 {
		return nil, fmt.Errorf("BingX API error %d: %s", posResp.Code, posResp.Msg)
	}

	var positions []OpenPosition
	for _, p := range posResp.Data {
		amt, err := strconv.ParseFloat(p.PositionAmt, 64)
		if err != nil || amt == 0 {
			continue
		}
		avgPrice, _ := strconv.ParseFloat(p.AvgPrice, 64)
		positions = append(positions, OpenPosition{
			Coin:     strings.TrimSuffix(p.Symbol, "-USDT"),
			Side:     p.PositionSide,
			Size:     amt,
			AvgPrice: avgPrice,
		})
	}
	return positions, nil
}
