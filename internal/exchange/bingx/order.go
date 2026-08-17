// internal/exchange/bingx/order.go
package bingx

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// orderResponse mirrors BingX's order-create/query response. BingX returns
// BOTH "orderId" (number) AND "orderID" (string) as sibling keys carrying
// the same value. Both must be tagged explicitly: encoding/json falls back
// to a case-insensitive match for any key without an exact-case tag, which
// would otherwise fold "orderID" onto the "orderId" field and crash trying
// to unmarshal a string into its int64 target - silently turning every
// successful fill into a reported failure.
type orderResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		Order struct {
			OrderID    int64  `json:"orderId"`
			OrderIDStr string `json:"orderID"`
		} `json:"order"`
	} `json:"data"`
}

// orderStatusResponse mirrors BingX's GET /trade/order response used to
// confirm whether a placed order actually filled (see WaitForFill).
type orderStatusResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		Order struct {
			Status      string `json:"status"`
			ExecutedQty string `json:"executedQty"`
		} `json:"order"`
	} `json:"data"`
}

// SetLeverage sets leverage for one side (LONG or SHORT) of a perpetual futures symbol.
func SetLeverage(apiKey, apiSecret, coin, positionSide string, leverage int) error {
	symbol := fmt.Sprintf("%s-USDT", coin)
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)

	query := buildSignedQuery(map[string]string{
		"symbol":    symbol,
		"side":      positionSide,
		"leverage":  strconv.Itoa(leverage),
		"timestamp": timestamp,
	}, apiSecret)

	req, err := http.NewRequest("POST", restBaseURL+"/openApi/swap/v2/trade/leverage?"+query, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-BX-APIKEY", apiKey)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	var r orderResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if r.Code != 0 {
		return fmt.Errorf("BingX API error %d: %s", r.Code, r.Msg)
	}
	return nil
}

// PlaceOrder places a limit order on the USDT-M perpetual futures market.
// side is "BUY" or "SELL"; positionSide is "LONG" or "SHORT".
//
// qty and price are rounded to the symbol's BingX-mandated decimal
// precision before submission: sending arbitrary decimal precision (e.g. a
// fixed 8 decimals for every symbol) is rejected by BingX for most symbols,
// since each contract has its own required precision and minimum quantity.
func PlaceOrder(apiKey, apiSecret, coin, side, positionSide string, qty, price float64) (string, error) {
	symbol := fmt.Sprintf("%s-USDT", coin)
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)

	qtyStr, err := FormatQty(coin, qty)
	if err != nil {
		return "", fmt.Errorf("failed to format qty for %s: %w", symbol, err)
	}
	priceStr, err := FormatPrice(coin, price)
	if err != nil {
		return "", fmt.Errorf("failed to format price for %s: %w", symbol, err)
	}

	query := buildSignedQuery(map[string]string{
		"symbol":       symbol,
		"side":         side,
		"positionSide": positionSide,
		"type":         "LIMIT",
		"quantity":     qtyStr,
		"price":        priceStr,
		"timestamp":    timestamp,
	}, apiSecret)

	req, err := http.NewRequest("POST", restBaseURL+"/openApi/swap/v2/trade/order?"+query, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-BX-APIKEY", apiKey)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	var r orderResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return "", fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if r.Code != 0 {
		return "", fmt.Errorf("BingX API error %d: %s", r.Code, r.Msg)
	}
	return strconv.FormatInt(r.Data.Order.OrderID, 10), nil
}

// QueryOrder returns the current order status ("NEW", "PARTIALLY_FILLED",
// "FILLED", "CANCELED", "REJECTED", "EXPIRED", ...) and cumulative executed
// quantity for orderID. Used by WaitForFill to confirm a placed order
// actually executed instead of trusting the order-create response alone (a
// limit order can be accepted by BingX and then sit unfilled or get
// cancelled).
func QueryOrder(apiKey, apiSecret, coin, orderID string) (status string, execQty float64, err error) {
	symbol := fmt.Sprintf("%s-USDT", coin)
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)

	query := buildSignedQuery(map[string]string{
		"symbol":    symbol,
		"orderId":   orderID,
		"timestamp": timestamp,
	}, apiSecret)

	req, err := http.NewRequest("GET", restBaseURL+"/openApi/swap/v2/trade/order?"+query, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("X-BX-APIKEY", apiKey)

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
	if statusResp.Code != 0 {
		return "", 0, fmt.Errorf("BingX API error %d: %s", statusResp.Code, statusResp.Msg)
	}

	qty, err := strconv.ParseFloat(statusResp.Data.Order.ExecutedQty, 64)
	if err != nil {
		return statusResp.Data.Order.Status, 0, nil
	}
	return statusResp.Data.Order.Status, qty, nil
}

// CancelOrder cancels a still-open order. Errors are ignored by callers when
// the order may have already filled or been cancelled by the exchange.
func CancelOrder(apiKey, apiSecret, coin, orderID string) error {
	symbol := fmt.Sprintf("%s-USDT", coin)
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)

	query := buildSignedQuery(map[string]string{
		"symbol":    symbol,
		"orderId":   orderID,
		"timestamp": timestamp,
	}, apiSecret)

	req, err := http.NewRequest("DELETE", restBaseURL+"/openApi/swap/v2/trade/order?"+query, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-BX-APIKEY", apiKey)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	var r orderResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return fmt.Errorf("failed to parse response: %w (body: %s)", err, body)
	}
	if r.Code != 0 {
		return fmt.Errorf("BingX API error %d: %s", r.Code, r.Msg)
	}
	return nil
}

// WaitForFill polls QueryOrder until orderID reaches a terminal state
// (FILLED/CANCELED/REJECTED/EXPIRED) or timeout elapses, returning the
// actual cumulative executed quantity. This exists because a successful
// order-create response only proves BingX accepted the order, not that it
// filled: a GTC limit order can sit unfilled indefinitely or get cancelled,
// and treating "accepted" as "filled" (the previous behavior) silently
// desyncs the strategy engine's position bookkeeping from real exchange
// state - this is exactly what left a naked, unhedged BingX leg open after
// a close order was accepted but never actually filled. Transient network
// errors while polling (this environment intermittently intercepts/resets
// BingX API calls) are retried rather than treated as "not filled". If the
// order is still open when timeout elapses, it is cancelled and the
// last-known executed quantity is returned.
func WaitForFill(apiKey, apiSecret, coin, orderID string, timeout time.Duration) (float64, error) {
	deadline := time.Now().Add(timeout)
	var lastStatus string
	var lastQty float64
	var lastErr error

	for time.Now().Before(deadline) {
		status, qty, err := QueryOrder(apiKey, apiSecret, coin, orderID)
		if err != nil {
			lastErr = err
			time.Sleep(600 * time.Millisecond)
			continue
		}
		lastStatus, lastQty, lastErr = status, qty, nil
		switch status {
		case "FILLED", "CANCELED", "REJECTED", "EXPIRED":
			return qty, nil
		}
		time.Sleep(500 * time.Millisecond)
	}

	// Still open (NEW/PARTIALLY_FILLED) when the deadline passed: cancel the
	// remainder so it doesn't fill unexpectedly later, then read back the
	// final executed quantity.
	_ = CancelOrder(apiKey, apiSecret, coin, orderID)
	if _, qty, err := QueryOrder(apiKey, apiSecret, coin, orderID); err == nil {
		return qty, nil
	} else {
		lastErr = err
	}
	if lastErr != nil {
		return lastQty, fmt.Errorf("order %s fill confirmation timed out (last status=%s): %w", orderID, lastStatus, lastErr)
	}
	return lastQty, fmt.Errorf("order %s did not fill within %s (last status=%s)", orderID, timeout, lastStatus)
}
