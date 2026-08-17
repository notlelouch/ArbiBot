// internal/exchange/bybit/account.go
package bybit

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type AccountBalance struct {
	Coin      string
	Wallet    string
	Available string
}

type walletBalanceResponse struct {
	RetCode int    `json:"retCode"`
	RetMsg  string `json:"retMsg"`
	Result  struct {
		List []struct {
			AccountType string `json:"accountType"`
			Coin        []struct {
				Coin                string `json:"coin"`
				WalletBalance       string `json:"walletBalance"`
				AvailableToWithdraw string `json:"availableToWithdraw"`
			} `json:"coin"`
		} `json:"list"`
	} `json:"result"`
}

// FetchBalances retrieves the Unified account wallet balance using Bybit's v5 signed API.
func FetchBalances(apiKey, apiSecret string, testnet bool) ([]AccountBalance, error) {
	baseURL := "https://api.bybit.com"
	if testnet {
		baseURL = "https://api-testnet.bybit.com"
	}

	endpoint := "/v5/account/wallet-balance"
	query := "accountType=UNIFIED"
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	recvWindow := "5000"

	payload := timestamp + apiKey + recvWindow + query
	mac := hmac.New(sha256.New, []byte(apiSecret))
	mac.Write([]byte(payload))
	signature := hex.EncodeToString(mac.Sum(nil))

	req, err := http.NewRequest("GET", baseURL+endpoint+"?"+query, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-BAPI-API-KEY", apiKey)
	req.Header.Set("X-BAPI-TIMESTAMP", timestamp)
	req.Header.Set("X-BAPI-RECV-WINDOW", recvWindow)
	req.Header.Set("X-BAPI-SIGN", signature)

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

	var balResp walletBalanceResponse
	if err := json.Unmarshal(body, &balResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if balResp.RetCode != 0 {
		return nil, fmt.Errorf("Bybit API error %d: %s", balResp.RetCode, balResp.RetMsg)
	}

	var balances []AccountBalance
	for _, acct := range balResp.Result.List {
		for _, c := range acct.Coin {
			balances = append(balances, AccountBalance{
				Coin:      c.Coin,
				Wallet:    c.WalletBalance,
				Available: c.AvailableToWithdraw,
			})
		}
	}
	return balances, nil
}

// OpenPosition is a currently open Bybit linear-perpetual position.
type OpenPosition struct {
	Coin     string  // base coin, e.g. "BTC" (symbol "BTCUSDT" with the "USDT" suffix stripped)
	Side     string  // "Buy" (long) or "Sell" (short)
	Size     float64 // position size in base-coin units
	AvgPrice float64 // exchange-reported average entry price
}

type positionListResponse struct {
	RetCode int    `json:"retCode"`
	RetMsg  string `json:"retMsg"`
	Result  struct {
		List []struct {
			Symbol   string `json:"symbol"`
			Side     string `json:"side"`
			Size     string `json:"size"`
			AvgPrice string `json:"avgPrice"`
		} `json:"list"`
	} `json:"result"`
}

// FetchOpenPositions returns all currently open USDT linear-perpetual
// positions across every symbol. Used at startup to reconcile the engine's
// in-memory position map against what's actually open on the exchange (e.g.
// positions left over from a previous process instance that a restart would
// otherwise silently orphan).
func FetchOpenPositions(apiKey, apiSecret string, testnet bool) ([]OpenPosition, error) {
	query := "category=linear&settleCoin=USDT"
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	recvWindow := "5000"

	payload := timestamp + apiKey + recvWindow + query
	mac := hmac.New(sha256.New, []byte(apiSecret))
	mac.Write([]byte(payload))
	signature := hex.EncodeToString(mac.Sum(nil))

	req, err := http.NewRequest("GET", baseURL(testnet)+"/v5/position/list?"+query, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-BAPI-API-KEY", apiKey)
	req.Header.Set("X-BAPI-TIMESTAMP", timestamp)
	req.Header.Set("X-BAPI-RECV-WINDOW", recvWindow)
	req.Header.Set("X-BAPI-SIGN", signature)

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

	var listResp positionListResponse
	if err := json.Unmarshal(body, &listResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if listResp.RetCode != 0 {
		return nil, fmt.Errorf("Bybit API error %d: %s", listResp.RetCode, listResp.RetMsg)
	}

	var positions []OpenPosition
	for _, p := range listResp.Result.List {
		size, err := strconv.ParseFloat(p.Size, 64)
		if err != nil || size == 0 {
			continue
		}
		avgPrice, _ := strconv.ParseFloat(p.AvgPrice, 64)
		positions = append(positions, OpenPosition{
			Coin:     strings.TrimSuffix(p.Symbol, "USDT"),
			Side:     p.Side,
			Size:     size,
			AvgPrice: avgPrice,
		})
	}
	return positions, nil
}
