// internal/exchange/bybit/order.go
package bybit

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

type orderResponse struct {
	RetCode int    `json:"retCode"`
	RetMsg  string `json:"retMsg"`
	Result  struct {
		OrderID string `json:"orderId"`
	} `json:"result"`
}

// orderStatusResponse mirrors Bybit's /v5/order/realtime response used to
// confirm whether a placed order actually filled (see WaitForFill).
type orderStatusResponse struct {
	RetCode int    `json:"retCode"`
	RetMsg  string `json:"retMsg"`
	Result  struct {
		List []struct {
			OrderStatus string `json:"orderStatus"`
			CumExecQty  string `json:"cumExecQty"`
		} `json:"list"`
	} `json:"result"`
}

func baseURL(testnet bool) string {
	if testnet {
		return "https://api-testnet.bybit.com"
	}
	return "https://api.bybit.com"
}

func signedRequest(apiKey, apiSecret, method, endpoint string, bodyMap map[string]any, testnet bool) ([]byte, error) {
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	recvWindow := "5000"

	bodyBytes := []byte("{}")
	if bodyMap != nil {
		b, err := json.Marshal(bodyMap)
		if err != nil {
			return nil, err
		}
		bodyBytes = b
	}

	payload := timestamp + apiKey + recvWindow + string(bodyBytes)
	mac := hmac.New(sha256.New, []byte(apiSecret))
	mac.Write([]byte(payload))
	signature := hex.EncodeToString(mac.Sum(nil))

	req, err := http.NewRequest(method, baseURL(testnet)+endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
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

	return io.ReadAll(resp.Body)
}

// SetLeverage sets both buy/sell leverage for a linear perpetual symbol.
// Bybit returns retCode 110043 ("leverage not modified") when it's already
// set to the requested value; that's treated as success.
func SetLeverage(apiKey, apiSecret, coin string, leverage int, testnet bool) error {
	symbol := coin + "USDT"
	lev := strconv.Itoa(leverage)
	body, err := signedRequest(apiKey, apiSecret, "POST", "/v5/position/set-leverage", map[string]any{
		"category":     "linear",
		"symbol":       symbol,
		"buyLeverage":  lev,
		"sellLeverage": lev,
	}, testnet)
	if err != nil {
		return err
	}

	var resp orderResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if resp.RetCode != 0 && resp.RetCode != 110043 {
		return fmt.Errorf("Bybit API error %d: %s", resp.RetCode, resp.RetMsg)
	}
	return nil
}

// PlaceOrder places a limit order on the linear perpetual market.
// side is "Buy" or "Sell". Set reduceOnly=true when closing an existing position.
//
// qty and price are rounded to the symbol's Bybit-mandated step sizes
// (qtyStep/tickSize) before submission: sending arbitrary decimal precision
// (e.g. a fixed 8 decimals for every symbol) is rejected by Bybit with
// "Qty invalid" / "Price invalid" (retCode 10001) for most symbols, since
// each one has its own required precision and minimum order quantity.
func PlaceOrder(apiKey, apiSecret, coin, side string, qty, price float64, reduceOnly, testnet bool) (string, error) {
	symbol := coin + "USDT"

	qtyStr, err := FormatQty(coin, qty, testnet)
	if err != nil {
		return "", fmt.Errorf("failed to format qty for %s: %w", symbol, err)
	}
	priceStr, err := FormatPrice(coin, price, testnet)
	if err != nil {
		return "", fmt.Errorf("failed to format price for %s: %w", symbol, err)
	}

	body, err := signedRequest(apiKey, apiSecret, "POST", "/v5/order/create", map[string]any{
		"category":    "linear",
		"symbol":      symbol,
		"side":        side,
		"orderType":   "Limit",
		"qty":         qtyStr,
		"price":       priceStr,
		"timeInForce": "GTC",
		"reduceOnly":  reduceOnly,
		"positionIdx": 0,
	}, testnet)
	if err != nil {
		return "", err
	}

	var resp orderResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if resp.RetCode != 0 {
		return "", fmt.Errorf("Bybit API error %d: %s", resp.RetCode, resp.RetMsg)
	}
	return resp.Result.OrderID, nil
}

// QueryOrder returns the current order status ("New", "PartiallyFilled",
// "Filled", "Cancelled", "Rejected", ...) and cumulative executed quantity
// for orderID. Used by WaitForFill to confirm a placed order actually
// executed instead of trusting the order-create response alone (a limit
// order can be accepted by Bybit and then sit unfilled or get cancelled).
func QueryOrder(apiKey, apiSecret, coin, orderID string, testnet bool) (status string, execQty float64, err error) {
	symbol := coin + "USDT"
	query := "category=linear&symbol=" + symbol + "&orderId=" + orderID
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	recvWindow := "5000"

	payload := timestamp + apiKey + recvWindow + query
	mac := hmac.New(sha256.New, []byte(apiSecret))
	mac.Write([]byte(payload))
	signature := hex.EncodeToString(mac.Sum(nil))

	req, err := http.NewRequest("GET", baseURL(testnet)+"/v5/order/realtime?"+query, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("X-BAPI-API-KEY", apiKey)
	req.Header.Set("X-BAPI-TIMESTAMP", timestamp)
	req.Header.Set("X-BAPI-RECV-WINDOW", recvWindow)
	req.Header.Set("X-BAPI-SIGN", signature)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", 0, err
	}

	var statusResp orderStatusResponse
	if err := json.Unmarshal(body, &statusResp); err != nil {
		return "", 0, fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if statusResp.RetCode != 0 {
		return "", 0, fmt.Errorf("Bybit API error %d: %s", statusResp.RetCode, statusResp.RetMsg)
	}
	if len(statusResp.Result.List) == 0 {
		return "", 0, fmt.Errorf("order %s not found", orderID)
	}

	o := statusResp.Result.List[0]
	qty, err := strconv.ParseFloat(o.CumExecQty, 64)
	if err != nil {
		return o.OrderStatus, 0, nil
	}
	return o.OrderStatus, qty, nil
}

// CancelOrder cancels a still-open order. Errors are ignored by callers when
// the order may have already filled or been cancelled by the exchange.
func CancelOrder(apiKey, apiSecret, coin, orderID string, testnet bool) error {
	symbol := coin + "USDT"
	body, err := signedRequest(apiKey, apiSecret, "POST", "/v5/order/cancel", map[string]any{
		"category": "linear",
		"symbol":   symbol,
		"orderId":  orderID,
	}, testnet)
	if err != nil {
		return err
	}
	var resp orderResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if resp.RetCode != 0 {
		return fmt.Errorf("Bybit API error %d: %s", resp.RetCode, resp.RetMsg)
	}
	return nil
}

// WaitForFill polls QueryOrder until orderID reaches a terminal state
// (Filled/Cancelled/Rejected/Deactivated) or timeout elapses, returning the
// actual cumulative executed quantity. This exists because a successful
// order-create response only proves Bybit accepted the order, not that it
// filled: a GTC limit order can sit unfilled indefinitely or get cancelled,
// and treating "accepted" as "filled" (the previous behavior) silently
// desyncs the strategy engine's position bookkeeping from real exchange
// state. Transient network errors while polling are retried rather than
// treated as "not filled". If the order is still open when timeout elapses,
// it is cancelled and the last-known executed quantity is returned.
func WaitForFill(apiKey, apiSecret, coin, orderID string, testnet bool, timeout time.Duration) (float64, error) {
	deadline := time.Now().Add(timeout)
	var lastStatus string
	var lastQty float64
	var lastErr error

	for time.Now().Before(deadline) {
		status, qty, err := QueryOrder(apiKey, apiSecret, coin, orderID, testnet)
		if err != nil {
			lastErr = err
			time.Sleep(500 * time.Millisecond)
			continue
		}
		lastStatus, lastQty, lastErr = status, qty, nil
		switch status {
		case "Filled", "Cancelled", "Rejected", "Deactivated":
			return qty, nil
		}
		time.Sleep(400 * time.Millisecond)
	}

	// Still open (New/PartiallyFilled) when the deadline passed: cancel the
	// remainder so it doesn't fill unexpectedly later, then read back the
	// final executed quantity.
	_ = CancelOrder(apiKey, apiSecret, coin, orderID, testnet)
	if _, qty, err := QueryOrder(apiKey, apiSecret, coin, orderID, testnet); err == nil {
		return qty, nil
	} else {
		lastErr = err
	}
	if lastErr != nil {
		return lastQty, fmt.Errorf("order %s fill confirmation timed out (last status=%s): %w", orderID, lastStatus, lastErr)
	}
	return lastQty, fmt.Errorf("order %s did not fill within %s (last status=%s)", orderID, timeout, lastStatus)
}
