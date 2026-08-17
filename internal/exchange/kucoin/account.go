// internal/exchange/kucoin/account.go
package kucoin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

type AccountBalance struct {
	Currency  string
	Type      string
	Balance   string
	Available string
}

type accountsResponse struct {
	Code string `json:"code"`
	Data []struct {
		Currency  string `json:"currency"`
		Type      string `json:"type"`
		Balance   string `json:"balance"`
		Available string `json:"available"`
	} `json:"data"`
	Msg string `json:"msg"`
}

// FetchBalances retrieves account balances using KuCoin's KC-API-KEY-VERSION 2 signed API.
func FetchBalances(apiKey, apiSecret, passphrase string) ([]AccountBalance, error) {
	endpoint := "/api/v1/accounts"
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)

	strToSign := timestamp + "GET" + endpoint
	mac := hmac.New(sha256.New, []byte(apiSecret))
	mac.Write([]byte(strToSign))
	signature := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	// KC-API-KEY-VERSION 2 requires the passphrase itself to be HMAC-signed.
	passMac := hmac.New(sha256.New, []byte(apiSecret))
	passMac.Write([]byte(passphrase))
	signedPassphrase := base64.StdEncoding.EncodeToString(passMac.Sum(nil))

	req, err := http.NewRequest("GET", "https://api.kucoin.com"+endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("KC-API-KEY", apiKey)
	req.Header.Set("KC-API-SIGN", signature)
	req.Header.Set("KC-API-TIMESTAMP", timestamp)
	req.Header.Set("KC-API-PASSPHRASE", signedPassphrase)
	req.Header.Set("KC-API-KEY-VERSION", "2")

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

	var accResp accountsResponse
	if err := json.Unmarshal(body, &accResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if accResp.Code != "200000" {
		return nil, fmt.Errorf("KuCoin API error code %s: %s", accResp.Code, accResp.Msg)
	}

	balances := make([]AccountBalance, 0, len(accResp.Data))
	for _, d := range accResp.Data {
		balances = append(balances, AccountBalance{
			Currency:  d.Currency,
			Type:      d.Type,
			Balance:   d.Balance,
			Available: d.Available,
		})
	}
	return balances, nil
}
