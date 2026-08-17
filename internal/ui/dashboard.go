package ui

import (
	"context"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/mum4k/termdash"
	"github.com/mum4k/termdash/cell"
	"github.com/mum4k/termdash/container"
	"github.com/mum4k/termdash/container/grid"
	"github.com/mum4k/termdash/linestyle"
	"github.com/mum4k/termdash/terminal/tcell"
	"github.com/mum4k/termdash/terminal/terminalapi"
	"github.com/mum4k/termdash/widgets/barchart"
	"github.com/mum4k/termdash/widgets/linechart"
	"github.com/mum4k/termdash/widgets/text"
)

const (
	redrawInterval = 250 * time.Millisecond
	maxHistorySize = 50
	topN           = 5
)

type CoinData struct {
	Timestamp    time.Time
	Symbol       string
	BuyExchange  string
	SellExchange string
	BuyPrice     float64
	SellPrice    float64
	Profit       float64
	Spread       float64
}

type ArbitrageDashboard struct {
	slotWidgets    [topN]*text.Text
	barChart       *barchart.BarChart
	lineChart      *linechart.LineChart
	updateChan     chan CoinData
	closeChan      chan struct{}
	spreadsHistory map[string][]float64
	profits        map[string]float64
	coins          []string
	chartColors    []cell.Color
	mu             sync.RWMutex
}

// NewArbitrageDashboard accepts the full universe of monitored symbols (e.g.
// every futures pair common to both exchanges). Only the top-N opportunities
// by absolute profit are shown in the fixed panels at any given time.
func NewArbitrageDashboard(coins []string) *ArbitrageDashboard {
	return &ArbitrageDashboard{
		coins: coins,
		chartColors: []cell.Color{
			cell.ColorGreen,
			cell.ColorBlue,
			cell.ColorCyan,
			cell.ColorMagenta,
			cell.ColorYellow,
		},
		updateChan:     make(chan CoinData, 100),
		closeChan:      make(chan struct{}),
		spreadsHistory: make(map[string][]float64),
		profits:        make(map[string]float64),
	}
}

func (ad *ArbitrageDashboard) InitWidgets() error {
	// Initialize the 5 fixed rank-slot widgets (symbol occupying each slot changes over time)
	for i := range ad.slotWidgets {
		widget, err := text.New(text.RollContent(), text.WrapAtWords())
		if err != nil {
			return fmt.Errorf("failed to create text widget for slot %d: %v", i, err)
		}
		ad.slotWidgets[i] = widget
	}

	// Initialize bar chart
	barChart, err := barchart.New(
		barchart.BarColors(ad.chartColors),
		barchart.ShowValues(),
	)
	if err != nil {
		return fmt.Errorf("failed to create bar chart: %v", err)
	}
	ad.barChart = barChart

	// Initialize line chart with proper options
	lineChart, err := linechart.New(
		linechart.AxesCellOpts(cell.FgColor(cell.ColorRed)),
		linechart.YLabelCellOpts(cell.FgColor(cell.ColorGreen)),
		linechart.XLabelCellOpts(cell.FgColor(cell.ColorGreen)),
	)
	if err != nil {
		return fmt.Errorf("failed to create line chart: %v", err)
	}
	ad.lineChart = lineChart

	return nil
}

// topSymbols returns up to topN symbols ranked by absolute profit, descending.
// Caller must hold ad.mu.
func (ad *ArbitrageDashboard) topSymbols() []string {
	type ranked struct {
		symbol string
		absPL  float64
	}
	ranks := make([]ranked, 0, len(ad.profits))
	for symbol, profit := range ad.profits {
		ranks = append(ranks, ranked{symbol: symbol, absPL: math.Abs(profit)})
	}
	sort.Slice(ranks, func(i, j int) bool { return ranks[i].absPL > ranks[j].absPL })

	n := topN
	if len(ranks) < n {
		n = len(ranks)
	}
	symbols := make([]string, n)
	for i := 0; i < n; i++ {
		symbols[i] = ranks[i].symbol
	}
	return symbols
}

func (ad *ArbitrageDashboard) processCoinUpdate(coinData CoinData) {
	ad.mu.Lock()
	defer ad.mu.Unlock()

	// Update profits
	ad.profits[coinData.Symbol] = coinData.Profit

	// Update spread history
	if len(ad.spreadsHistory[coinData.Symbol]) >= maxHistorySize {
		ad.spreadsHistory[coinData.Symbol] = ad.spreadsHistory[coinData.Symbol][1:]
	}
	ad.spreadsHistory[coinData.Symbol] = append(ad.spreadsHistory[coinData.Symbol], coinData.Spread)

	// Re-rank and refresh the top-N slots, bar chart, and line chart every update
	// since the coin currently holding a slot can change as spreads move.
	top := ad.topSymbols()
	ad.refreshSlots(top)
	ad.refreshBarChart(top)
	ad.refreshLineChart(top)
}

// refreshSlots writes the current top-N coin data into the fixed rank widgets.
// Caller must hold ad.mu.
func (ad *ArbitrageDashboard) refreshSlots(top []string) {
	for i, widget := range ad.slotWidgets {
		widget.Reset()
		if i >= len(top) {
			continue
		}
		symbol := top[i]
		widget.Write(fmt.Sprintf(`%s
P/L: %.4f%%  Spr: %.4f%%`,
			symbol, ad.profits[symbol], lastOrZero(ad.spreadsHistory[symbol]),
		))
	}
}

func lastOrZero(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	return vals[len(vals)-1]
}

// refreshBarChart updates the bar chart to show the top-N symbols and labels.
// Caller must hold ad.mu.
func (ad *ArbitrageDashboard) refreshBarChart(top []string) {
	barData := make([]int, len(top))
	maxVal := 1
	for i, symbol := range top {
		barData[i] = int(math.Abs(ad.profits[symbol]) * 20000)
		if barData[i] > maxVal {
			maxVal = barData[i]
		}
	}
	// max must be >= the largest bar value, otherwise Values() rejects the
	// update and the chart silently stops rendering.
	ad.barChart.Values(barData, maxVal, barchart.Labels(top))
}

// refreshLineChart updates the spread-history series for the top-N symbols.
// Caller must hold ad.mu.
func (ad *ArbitrageDashboard) refreshLineChart(top []string) {
	// Clear previously plotted series that may have dropped out of the top-N.
	for _, symbol := range ad.coins {
		ad.lineChart.Series(symbol, []float64{}, linechart.SeriesCellOpts(cell.FgColor(cell.ColorDefault)))
	}

	for i, symbol := range top {
		if spreads, ok := ad.spreadsHistory[symbol]; ok && len(spreads) > 0 {
			ad.lineChart.Series(symbol,
				spreads,
				linechart.SeriesCellOpts(cell.FgColor(ad.chartColors[i%len(ad.chartColors)])),
			)
		}
	}
}

func CreateGridLayout(ad *ArbitrageDashboard) ([]container.Option, error) {
	builder := grid.New()

	builder.Add(
		grid.RowHeightPerc(35,
			createRankWidgetsRow(ad.slotWidgets)...,
		),
		grid.RowHeightPerc(65,
			grid.ColWidthPerc(50,
				grid.Widget(ad.barChart,
					container.Border(linestyle.Light),
					container.BorderTitle(" Top Arbitrage Profits "),
				),
			),
			grid.ColWidthPerc(50,
				grid.Widget(ad.lineChart,
					container.Border(linestyle.Light),
					container.BorderTitle(" Top Arbitrage Spread History "),
				),
			),
		),
	)

	gridOpts, err := builder.Build()
	if err != nil {
		return nil, err
	}
	return gridOpts, nil
}

func createRankWidgetsRow(slotWidgets [topN]*text.Text) []grid.Element {
	var elements []grid.Element
	for i, widget := range slotWidgets {
		elements = append(elements,
			grid.ColWidthPerc(20,
				grid.Widget(widget,
					container.Border(linestyle.Light),
					container.BorderTitle(fmt.Sprintf(" Rank #%d ", i+1)),
				),
			),
		)
	}
	return elements
}

func (ad *ArbitrageDashboard) StartUpdateListener(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case coinData := <-ad.updateChan:
				ad.processCoinUpdate(coinData)
			}
		}
	}()
}

func RunDashboard(ctx context.Context, ad *ArbitrageDashboard) error {
	t, err := tcell.New(tcell.ColorMode(terminalapi.ColorMode256))
	if err != nil {
		return fmt.Errorf("failed to initialize terminal: %v", err)
	}
	defer t.Close()

	gridOpts, err := CreateGridLayout(ad)
	if err != nil {
		return fmt.Errorf("failed to build grid layout: %v", err)
	}

	c, err := container.New(t, gridOpts...)
	if err != nil {
		return fmt.Errorf("failed to create root container: %v", err)
	}

	return termdash.Run(ctx, t, c, termdash.RedrawInterval(redrawInterval))
}

func (ad *ArbitrageDashboard) SendCoinData(data CoinData) {
	ad.updateChan <- data
}
