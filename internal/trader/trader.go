// internal/trader/trader.go
package trader

import (
	"fmt"
	"strconv"
	"time"

	"notlelouch/ArbiBot/internal/exchange/bingx"
	"notlelouch/ArbiBot/internal/exchange/bybit"
)

// fillConfirmTimeout bounds how long a placed order is given to fill before
// it's cancelled and treated as (partially or fully) unfilled. Kept short
// since these are near-market limit orders meant to fill immediately; a
// resting/unfilled order past this window means the signal price has likely
// moved on, so it's better to cancel and let the strategy re-evaluate.
const fillConfirmTimeout = 8 * time.Second

// LiveTrader places real limit orders on Bybit and BingX futures.
// All positions use the configured leverage, set once per symbol/exchange
// before the first order.
type LiveTrader struct {
	BybitAPIKey, BybitAPISecret string
	BybitTestnet                bool
	BingXAPIKey, BingXAPISecret string
	Leverage                    int

	leverageSet map[string]bool
}

func NewLiveTrader(bybitKey, bybitSecret string, bybitTestnet bool, bingxKey, bingxSecret string, leverage int) *LiveTrader {
	return &LiveTrader{
		BybitAPIKey:    bybitKey,
		BybitAPISecret: bybitSecret,
		BybitTestnet:   bybitTestnet,
		BingXAPIKey:    bingxKey,
		BingXAPISecret: bingxSecret,
		Leverage:       leverage,
		leverageSet:    make(map[string]bool),
	}
}

// SetLeverage sets the configured leverage for a symbol on the given exchange, once.
func (t *LiveTrader) SetLeverage(exchange, symbol string) error {
	key := exchange + ":" + symbol
	if t.leverageSet[key] {
		return nil
	}

	var err error
	switch exchange {
	case "Bybit":
		err = bybit.SetLeverage(t.BybitAPIKey, t.BybitAPISecret, symbol, t.Leverage, t.BybitTestnet)
	case "BingX":
		if err = bingx.SetLeverage(t.BingXAPIKey, t.BingXAPISecret, symbol, "LONG", t.Leverage); err == nil {
			err = bingx.SetLeverage(t.BingXAPIKey, t.BingXAPISecret, symbol, "SHORT", t.Leverage)
		}
	default:
		return fmt.Errorf("unknown exchange %q", exchange)
	}
	if err != nil {
		return err
	}
	t.leverageSet[key] = true
	return nil
}

func (t *LiveTrader) NormalizeQty(exchange, symbol string, qty float64) (float64, error) {
	switch exchange {
	case "Bybit":
		qtyStr, err := bybit.FormatQty(symbol, qty, t.BybitTestnet)
		if err != nil {
			return 0, err
		}
		return strconv.ParseFloat(qtyStr, 64)
	case "BingX":
		qtyStr, err := bingx.FormatQty(symbol, qty)
		if err != nil {
			return 0, err
		}
		return strconv.ParseFloat(qtyStr, 64)
	default:
		return 0, fmt.Errorf("unknown exchange %q", exchange)
	}
}

// placeAndConfirm places an order on the given exchange and blocks until the
// order is confirmed filled (fully or partially) via the exchange's own
// order-status endpoint, rather than trusting the order-create response
// alone. A successful order-create response only proves the exchange
// *accepted* the order; a GTC limit order can still sit unfilled or get
// cancelled, and treating "accepted" as "filled" silently desyncs the
// strategy engine's position bookkeeping from real exchange state (this
// happened in practice: a close order was accepted, logged as a successful
// close, and deleted from the engine's memory, while the order itself was
// actually cancelled unfilled - leaving a real, unhedged position on the
// exchange with no bot tracking it). Returns the actual filled quantity,
// which may be less than requested (or zero) if the order didn't fully fill
// before fillConfirmTimeout.
func (t *LiveTrader) placeAndConfirm(exchange, symbol, side string, qty, price float64, reduceOnly bool) (float64, string, error) {
	switch exchange {
	case "Bybit":
		orderID, err := bybit.PlaceOrder(t.BybitAPIKey, t.BybitAPISecret, symbol, side, qty, price, reduceOnly, t.BybitTestnet)
		if err != nil {
			return 0, "", err
		}
		filledQty, err := bybit.WaitForFill(t.BybitAPIKey, t.BybitAPISecret, symbol, orderID, t.BybitTestnet, fillConfirmTimeout)
		return filledQty, orderID, err
	case "BingX":
		bingxSide, positionSide := bingxSideAndPosition(side, reduceOnly)
		orderID, err := bingx.PlaceOrder(t.BingXAPIKey, t.BingXAPISecret, symbol, bingxSide, positionSide, qty, price)
		if err != nil {
			return 0, "", err
		}
		filledQty, err := bingx.WaitForFill(t.BingXAPIKey, t.BingXAPISecret, symbol, orderID, fillConfirmTimeout)
		return filledQty, orderID, err
	default:
		return 0, "", fmt.Errorf("unknown exchange %q", exchange)
	}
}

// bingxSideAndPosition maps a Bybit-style side ("Buy"/"Sell") plus
// reduceOnly flag onto BingX's side ("BUY"/"SELL") + positionSide
// ("LONG"/"SHORT") pair, matching the four call sites below: opening a long
// is BUY/LONG, opening a short is SELL/SHORT, closing a long is SELL/LONG,
// closing a short is BUY/SHORT.
func bingxSideAndPosition(side string, reduceOnly bool) (string, string) {
	if !reduceOnly {
		if side == "Buy" {
			return "BUY", "LONG"
		}
		return "SELL", "SHORT"
	}
	if side == "Sell" {
		return "SELL", "LONG"
	}
	return "BUY", "SHORT"
}

func (t *LiveTrader) OpenLong(exchange, symbol string, qty, price float64) (float64, string, error) {
	return t.placeAndConfirm(exchange, symbol, "Buy", qty, price, false)
}

func (t *LiveTrader) OpenShort(exchange, symbol string, qty, price float64) (float64, string, error) {
	return t.placeAndConfirm(exchange, symbol, "Sell", qty, price, false)
}

func (t *LiveTrader) CloseLong(exchange, symbol string, qty, price float64) (float64, string, error) {
	return t.placeAndConfirm(exchange, symbol, "Sell", qty, price, true)
}

func (t *LiveTrader) CloseShort(exchange, symbol string, qty, price float64) (float64, string, error) {
	return t.placeAndConfirm(exchange, symbol, "Buy", qty, price, true)
}
