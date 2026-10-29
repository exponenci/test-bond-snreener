// Package replay evaluates explicitly hypothetical, point-in-time bond decisions.
// It is not a live trading or strategy-promotion engine.
package replay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"time"
)

const Version = "m7-synthetic-replay-v1"

const (
	StateOK           = "OK"
	StateUndefined    = "UNDEFINED"
	StateInsufficient = "INSUFFICIENT_EVIDENCE"
)

// Availability keeps a correction or late retrieval out of an earlier decision.
type Availability struct {
	PublishedAt time.Time `json:"published_at"`
	EffectiveAt time.Time `json:"effective_at"`
	RetrievedAt time.Time `json:"retrieved_at"`
	SourceRef   string    `json:"source_ref"`
}

type Instrument struct {
	Ref               string `json:"ref"`
	Kind              string `json:"kind"`      // CORPORATE or OFZ
	Lifecycle         string `json:"lifecycle"` // ACTIVE, MATURED, DELISTED, DEFAULTED, RESTRUCTURED, ILLIQUID
	LotSize           int64  `json:"lot_size"`
	FaceKopecksPerLot int64  `json:"face_kopecks_per_lot"`
	DurationBPSYears  int64  `json:"duration_bps_years"`
}

type Quote struct {
	InstrumentRef string       `json:"instrument_ref"`
	Available     Availability `json:"available"`
	BidKopecks    int64        `json:"bid_kopecks_per_lot"`
	AskKopecks    int64        `json:"ask_kopecks_per_lot"`
	BidDepthLots  int64        `json:"bid_depth_lots"`
	AskDepthLots  int64        `json:"ask_depth_lots"`
	TurnoverLots  int64        `json:"turnover_lots"`
}

// Event amounts are per held lot; default and delisting carry no synthetic cash.
type Event struct {
	ID            string       `json:"id"`
	InstrumentRef string       `json:"instrument_ref"`
	Kind          string       `json:"kind"` // COUPON, PRINCIPAL, DEFAULT, RECOVERY, DELIST, RESTRUCTURE
	AmountKopecks int64        `json:"amount_kopecks_per_lot"`
	Available     Availability `json:"available"`
}

type Observation struct {
	At     time.Time `json:"at"`
	Quotes []Quote   `json:"quotes"`
	Events []Event   `json:"events"`
}

type Holding struct {
	InstrumentRef      string `json:"instrument_ref"`
	Lots               int64  `json:"lots"`
	TaxBasisKopecksLot int64  `json:"tax_basis_kopecks_per_lot"`
}

type Order struct {
	DecisionAt    time.Time `json:"decision_at"`
	InstrumentRef string    `json:"instrument_ref"`
	Side          string    `json:"side"` // BUY or SELL
	Lots          int64     `json:"lots"`
	EvidenceRefs  []string  `json:"evidence_refs"`
}

type Assumptions struct {
	CommissionBPS             int64 `json:"commission_bps"`
	IncomeTaxBPS              int64 `json:"income_tax_bps"`
	SlippageBPS               int64 `json:"slippage_bps"`
	ImpactBPS                 int64 `json:"impact_bps"`
	ParticipationBPS          int64 `json:"participation_bps"`
	LatencySeconds            int64 `json:"latency_seconds"`
	MaxQuoteAgeSeconds        int64 `json:"max_quote_age_seconds"`
	CashYieldBPS              int64 `json:"cash_yield_bps"`
	RecoveryBPS               int64 `json:"recovery_bps"`
	RecoveryDelayDays         int64 `json:"recovery_delay_days"`
	MaxOFZDurationGapBPSYears int64 `json:"max_ofz_duration_gap_bps_years"`
}

type Input struct {
	Synthetic          bool          `json:"synthetic"`
	From               time.Time     `json:"from"`
	To                 time.Time     `json:"to"`
	TrainingEnd        time.Time     `json:"training_end"`
	ParametersFrozenAt time.Time     `json:"parameters_frozen_at"`
	ParameterVersion   string        `json:"parameter_version"`
	InitialCashKopecks int64         `json:"initial_cash_kopecks"`
	InitialHoldings    []Holding     `json:"initial_holdings"`
	Instruments        []Instrument  `json:"instruments"`
	Observations       []Observation `json:"observations"`
	Orders             []Order       `json:"orders"`
	Assumptions        Assumptions   `json:"assumptions"`
}

type Metric struct {
	State  string  `json:"state"`
	Value  float64 `json:"value,omitempty"`
	Reason string  `json:"reason,omitempty"`
}

type Fill struct {
	At              time.Time `json:"at"`
	InstrumentRef   string    `json:"instrument_ref"`
	Side            string    `json:"side"`
	RequestedLots   int64     `json:"requested_lots"`
	FilledLots      int64     `json:"filled_lots"`
	PriceKopecksLot int64     `json:"price_kopecks_per_lot"`
	FeeKopecks      int64     `json:"fee_kopecks"`
	TaxKopecks      int64     `json:"tax_kopecks"`
	Status          string    `json:"status"` // FILLED, PARTIAL, MISSED
	Reason          string    `json:"reason,omitempty"`
}

type Point struct {
	At         time.Time `json:"at"`
	NAVKopecks int64     `json:"nav_kopecks"`
}

type Summary struct {
	Name                   string  `json:"name"`
	State                  string  `json:"state"`
	OpeningLots            int64   `json:"opening_lots,omitempty"`
	OpeningFeeKopecks      int64   `json:"opening_fee_kopecks,omitempty"`
	StartNAVKopecks        int64   `json:"start_nav_kopecks"`
	EndNAVKopecks          int64   `json:"end_nav_kopecks"`
	AnnualizedNetReturn    Metric  `json:"annualized_net_return"`
	MaximumDrawdown        Metric  `json:"maximum_drawdown"`
	Volatility             Metric  `json:"volatility"`
	ExpectedShortfall      Metric  `json:"expected_shortfall"`
	DownsideCapture        Metric  `json:"downside_capture"`
	Turnover               Metric  `json:"turnover"`
	LiquidityConsumption   Metric  `json:"liquidity_consumption"`
	Calibration            Metric  `json:"calibration"`
	StatisticalUncertainty Metric  `json:"statistical_uncertainty"`
	Points                 []Point `json:"points"`
}

type Report struct {
	Version               string       `json:"version"`
	Synthetic             bool         `json:"synthetic"`
	State                 string       `json:"state"`
	Reason                string       `json:"reason"`
	ValuationConvention   string       `json:"valuation_convention"`
	BenchmarkConvention   string       `json:"benchmark_convention"`
	InputSHA256           string       `json:"input_sha256"`
	From                  time.Time    `json:"from"`
	To                    time.Time    `json:"to"`
	TrainingEnd           time.Time    `json:"training_end"`
	ParameterVersion      string       `json:"parameter_version"`
	Universe              []Instrument `json:"universe"`
	Assumptions           Assumptions  `json:"assumptions"`
	Strategy              Summary      `json:"strategy"`
	CashBenchmark         Summary      `json:"cash_benchmark"`
	OFZBenchmark          Summary      `json:"ofz_benchmark"`
	UnchangedBenchmark    Summary      `json:"unchanged_benchmark"`
	Fills                 []Fill       `json:"fills"`
	CommissionKopecks     int64        `json:"commission_kopecks"`
	TaxKopecks            int64        `json:"tax_kopecks"`
	SlippageImpactKopecks int64        `json:"slippage_impact_kopecks"`
	DefaultLossKopecks    int64        `json:"default_loss_kopecks"`
	MissedFills           int          `json:"missed_fills"`
	Findings              []string     `json:"findings"`
}

func (a Availability) visible(at time.Time) bool {
	return a.SourceRef != "" && !a.PublishedAt.IsZero() && !a.EffectiveAt.IsZero() && !a.RetrievedAt.IsZero() && !a.PublishedAt.After(a.RetrievedAt) && !a.PublishedAt.After(at) && !a.EffectiveAt.After(at) && !a.RetrievedAt.After(at)
}

func money(v *big.Int) (int64, error) {
	if !v.IsInt64() {
		return 0, errors.New("replay money overflow")
	}
	return v.Int64(), nil
}

func add(a, b int64) (int64, error) { return money(new(big.Int).Add(big.NewInt(a), big.NewInt(b))) }
func sub(a, b int64) (int64, error) { return money(new(big.Int).Sub(big.NewInt(a), big.NewInt(b))) }
func mul(a, b int64) (int64, error) { return money(new(big.Int).Mul(big.NewInt(a), big.NewInt(b))) }
func bpsCeil(amount, rate int64) (int64, error) {
	if amount < 0 || rate < 0 {
		return 0, errors.New("negative bps input")
	}
	v := new(big.Int).Mul(big.NewInt(amount), big.NewInt(rate))
	v.Add(v, big.NewInt(9999))
	v.Quo(v, big.NewInt(10000))
	return money(v)
}
func bpsFloor(amount, rate int64) (int64, error) {
	if amount < 0 || rate < 0 {
		return 0, errors.New("negative bps input")
	}
	v := new(big.Int).Mul(big.NewInt(amount), big.NewInt(rate))
	v.Quo(v, big.NewInt(10000))
	return money(v)
}

func validate(in Input) error {
	if !in.Synthetic {
		return errors.New("only explicitly synthetic replay input is supported")
	}
	if in.From.IsZero() || in.To.IsZero() || !in.To.After(in.From) || in.TrainingEnd.IsZero() || !in.TrainingEnd.Before(in.From) || in.ParametersFrozenAt.IsZero() || in.ParametersFrozenAt.After(in.TrainingEnd) || in.ParameterVersion == "" {
		return errors.New("invalid frozen train/evaluation split")
	}
	if in.InitialCashKopecks < 0 || len(in.Instruments) == 0 || len(in.Observations) < 2 {
		return errors.New("incomplete initial portfolio or replay observations")
	}
	a := in.Assumptions
	for _, v := range []int64{a.CommissionBPS, a.IncomeTaxBPS, a.SlippageBPS, a.ImpactBPS, a.ParticipationBPS, a.CashYieldBPS, a.RecoveryBPS, a.MaxOFZDurationGapBPSYears} {
		if v < 0 || v > 10000 {
			return errors.New("invalid replay basis-point assumption")
		}
	}
	if a.ParticipationBPS == 0 || a.LatencySeconds < 0 || a.LatencySeconds > 3600 || a.MaxQuoteAgeSeconds <= 0 || a.MaxQuoteAgeSeconds > 86400 || a.RecoveryDelayDays < 0 || a.RecoveryDelayDays > 3650 || a.CashYieldBPS != 0 {
		return errors.New("invalid replay fill or recovery assumption")
	}
	if a.SlippageBPS+a.ImpactBPS >= 10000 {
		return errors.New("unpriceable slippage or impact")
	}
	seen := map[string]Instrument{}
	for _, x := range in.Instruments {
		if x.Ref == "" || x.LotSize <= 0 || x.FaceKopecksPerLot <= 0 || x.DurationBPSYears < 0 || (x.Kind != "CORPORATE" && x.Kind != "OFZ") || (x.Lifecycle != "ACTIVE" && x.Lifecycle != "MATURED" && x.Lifecycle != "DELISTED" && x.Lifecycle != "DEFAULTED" && x.Lifecycle != "RESTRUCTURED" && x.Lifecycle != "ILLIQUID") {
			return fmt.Errorf("invalid instrument %q", x.Ref)
		}
		if _, ok := seen[x.Ref]; ok {
			return errors.New("duplicate instrument")
		}
		seen[x.Ref] = x
	}
	for _, h := range in.InitialHoldings {
		if _, ok := seen[h.InstrumentRef]; !ok || h.Lots <= 0 || h.TaxBasisKopecksLot <= 0 {
			return errors.New("invalid initial holding")
		}
	}
	seenEvents := map[string]bool{}
	for i, o := range in.Observations {
		if o.At.IsZero() || o.At.Before(in.From) || o.At.After(in.To) || i > 0 && !o.At.After(in.Observations[i-1].At) {
			return errors.New("observations must be ordered and within evaluation window")
		}
		seenQuotes := map[string]bool{}
		eventKinds := map[string]map[string]bool{}
		for _, q := range o.Quotes {
			if _, ok := seen[q.InstrumentRef]; !ok || seenQuotes[q.InstrumentRef] || !q.Available.visible(o.At) || q.BidKopecks <= 0 || q.AskKopecks < q.BidKopecks || q.BidDepthLots < 0 || q.AskDepthLots < 0 || q.TurnoverLots < 0 {
				return errors.New("invalid or look-ahead quote")
			}
			seenQuotes[q.InstrumentRef] = true
		}
		for _, e := range o.Events {
			if _, ok := seen[e.InstrumentRef]; !ok || e.ID == "" || seenEvents[e.ID] || !e.Available.visible(o.At) || e.AmountKopecks < 0 {
				return errors.New("invalid or look-ahead event")
			}
			if i > 0 && !e.Available.EffectiveAt.After(in.Observations[i-1].At) {
				return errors.New("late-effective event would revise a prior replay valuation")
			}
			seenEvents[e.ID] = true
			if eventKinds[e.InstrumentRef] == nil {
				eventKinds[e.InstrumentRef] = map[string]bool{}
			}
			eventKinds[e.InstrumentRef][e.Kind] = true
			switch e.Kind {
			case "COUPON", "PRINCIPAL", "DEFAULT", "RECOVERY", "DELIST", "RESTRUCTURE":
			default:
				return errors.New("unsupported event")
			}
			if (e.Kind == "DEFAULT" || e.Kind == "DELIST" || e.Kind == "RESTRUCTURE") && e.AmountKopecks != 0 {
				return errors.New("lifecycle event cannot invent cash")
			}
			if e.Kind == "PRINCIPAL" && e.AmountKopecks != seen[e.InstrumentRef].FaceKopecksPerLot {
				return errors.New("partial amortization is unsupported by replay")
			}
		}
		for _, kinds := range eventKinds {
			if kinds["DEFAULT"] && (kinds["COUPON"] || kinds["PRINCIPAL"]) {
				return errors.New("default conflicts with same-observation payment")
			}
		}
	}
	if !in.Observations[0].At.Equal(in.From) || !in.Observations[len(in.Observations)-1].At.Equal(in.To) {
		return errors.New("evaluation boundaries require observations")
	}
	for _, o := range in.Orders {
		if _, ok := seen[o.InstrumentRef]; !ok || o.DecisionAt.Before(in.From) || !o.DecisionAt.Before(in.To) || (o.Side != "BUY" && o.Side != "SELL") || o.Lots <= 0 || len(o.EvidenceRefs) == 0 {
			return errors.New("invalid decision")
		}
		// A decision must coincide with a fully pinned observation; the source refs
		// must exist in that observation, not in a later correction.
		var snap *Observation
		for i := range in.Observations {
			if in.Observations[i].At.Equal(o.DecisionAt) {
				snap = &in.Observations[i]
				break
			}
		}
		if snap == nil {
			return errors.New("decision has no pinned observation")
		}
		refs := map[string]bool{}
		for _, q := range snap.Quotes {
			if q.InstrumentRef == o.InstrumentRef {
				refs[q.Available.SourceRef] = true
			}
		}
		for _, e := range snap.Events {
			if e.InstrumentRef == o.InstrumentRef {
				refs[e.Available.SourceRef] = true
			}
		}
		for _, ref := range o.EvidenceRefs {
			if !refs[ref] {
				return errors.New("decision cites unavailable evidence")
			}
		}
	}
	return nil
}

func hashInput(in Input) (string, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

// Run rejects unsupported or temporally invalid evidence before simulating any fill.
func Run(in Input) (Report, error) {
	if err := validate(in); err != nil {
		return Report{}, err
	}
	hash, err := hashInput(in)
	if err != nil {
		return Report{}, err
	}
	r := Report{Version: Version, Synthetic: true, State: StateInsufficient, Reason: "Synthetic fixture and short evaluation window cannot pass RFC 0005 promotion gates", ValuationConvention: "net hypothetical liquidation at executable bid after depth, participation, slippage, impact, commission, and positive-gain tax; not a realized fill", BenchmarkConvention: "cash is zero-yield broker cash; OFZ replaces only the starting bond sleeve after hypothetical liquidation costs and lot rounding; unchanged retains starting holdings", InputSHA256: hash, From: in.From.UTC(), To: in.To.UTC(), TrainingEnd: in.TrainingEnd.UTC(), ParameterVersion: in.ParameterVersion, Universe: append([]Instrument(nil), in.Instruments...), Assumptions: in.Assumptions, Findings: []string{"Hypothetical observations, not historical market data", "Frozen single evaluation window, not validated walk-forward testing", "No expert-reviewed strategy decisions or out-of-sample regime coverage", "No live shadow, policy-violation, reconciliation, or rollback proof"}}
	strategy, fills, costs, err := simulate(in, in.Orders, "STRATEGY")
	if err != nil {
		return Report{}, err
	}
	unchanged, _, _, err := simulate(in, nil, "UNCHANGED")
	if err != nil {
		return Report{}, err
	}
	cash, err := cashBenchmark(in)
	if err != nil {
		return Report{}, err
	}
	ofz, err := ofzBenchmark(in)
	if err != nil {
		return Report{}, err
	}
	r.Strategy, r.Fills, r.UnchangedBenchmark, r.CashBenchmark, r.OFZBenchmark = strategy, fills, unchanged, cash, ofz
	r.CommissionKopecks, r.TaxKopecks, r.SlippageImpactKopecks, r.DefaultLossKopecks = costs.fees, costs.taxes, costs.slippage, costs.defaultLoss
	for _, fill := range fills {
		if fill.Status == "MISSED" || fill.Status == "PARTIAL" {
			r.MissedFills++
		}
	}
	return r, nil
}

type costTotals struct{ fees, taxes, slippage, defaultLoss int64 }

type position struct {
	lots, basis        int64
	defaulted, retired bool
}

type quoteCapacity struct {
	bidLots, askLots, turnoverLots, initialTurnoverLots int64
}

func simulate(in Input, orders []Order, name string) (Summary, []Fill, costTotals, error) {
	positions := map[string]*position{}
	for _, h := range in.InitialHoldings {
		if positions[h.InstrumentRef] != nil {
			return Summary{}, nil, costTotals{}, errors.New("duplicate initial holding")
		}
		positions[h.InstrumentRef] = &position{lots: h.Lots, basis: h.TaxBasisKopecksLot}
	}
	cash := in.InitialCashKopecks
	var fills []Fill
	var totals costTotals
	lifecycle := map[string]string{}
	defaults := map[string]time.Time{}
	defaultBasis := map[string]int64{}
	recovered := map[string]int64{}
	for _, x := range in.Instruments {
		lifecycle[x.Ref] = "ACTIVE"
	}
	var points []Point
	var pending []Order
	orderByTime := map[int64][]Order{}
	for _, o := range orders {
		orderByTime[o.DecisionAt.UnixNano()] = append(orderByTime[o.DecisionAt.UnixNano()], o)
	}
	var tradeValue int64
	var maxConsumption float64
	for i, snap := range in.Observations {
		if i > 0 {
			var err error
			cash, err = accrueCash(cash, in.Observations[i-1].At, snap.At, in.Assumptions.CashYieldBPS)
			if err != nil {
				return Summary{}, nil, costTotals{}, err
			}
		}
		quotes := map[string]Quote{}
		capacities := map[string]*quoteCapacity{}
		for _, q := range snap.Quotes {
			quotes[q.InstrumentRef] = q
			capLots, err := bpsFloor(q.TurnoverLots, in.Assumptions.ParticipationBPS)
			if err != nil {
				return Summary{}, nil, costTotals{}, err
			}
			capacities[q.InstrumentRef] = &quoteCapacity{bidLots: q.BidDepthLots, askLots: q.AskDepthLots, turnoverLots: capLots, initialTurnoverLots: capLots}
		}
		// Process dated cash entitlements before terminal events, regardless of
		// the order in which a provider returned same-observation components.
		events := append([]Event(nil), snap.Events...)
		sort.SliceStable(events, func(i, j int) bool { return eventPriority(events[i].Kind) < eventPriority(events[j].Kind) })
		for _, e := range events {
			prior := lifecycle[e.InstrumentRef]
			switch e.Kind {
			case "DEFAULT":
				if prior != "ACTIVE" {
					return Summary{}, nil, costTotals{}, errors.New("duplicate or contradictory default")
				}
				lifecycle[e.InstrumentRef] = "DEFAULTED"
				defaults[e.InstrumentRef] = e.Available.EffectiveAt
			case "DELIST", "RESTRUCTURE", "PRINCIPAL":
				if prior != "ACTIVE" {
					return Summary{}, nil, costTotals{}, errors.New("contradictory lifecycle event")
				}
				lifecycle[e.InstrumentRef] = e.Kind
			case "RECOVERY":
				defaultAt, ok := defaults[e.InstrumentRef]
				if !ok || prior != "DEFAULTED" || e.Available.EffectiveAt.Before(defaultAt.Add(time.Duration(in.Assumptions.RecoveryDelayDays)*24*time.Hour)) {
					return Summary{}, nil, costTotals{}, errors.New("recovery before documented default or delay")
				}
				face := instrument(in.Instruments, e.InstrumentRef).FaceKopecksPerLot
				expected, x := bpsFloor(face, in.Assumptions.RecoveryBPS)
				if x != nil {
					return Summary{}, nil, costTotals{}, x
				}
				if e.AmountKopecks != expected {
					return Summary{}, nil, costTotals{}, errors.New("recovery amount disagrees with frozen assumption")
				}
				lifecycle[e.InstrumentRef] = "RECOVERED"
			case "COUPON":
				if prior != "ACTIVE" {
					return Summary{}, nil, costTotals{}, errors.New("coupon after adverse lifecycle event")
				}
			}
			p := positions[e.InstrumentRef]
			if p == nil || p.lots == 0 {
				continue
			}
			var err error
			switch e.Kind {
			case "COUPON":
				gross, x := mul(p.lots, e.AmountKopecks)
				if x != nil {
					return Summary{}, nil, costTotals{}, x
				}
				tax, x := bpsCeil(gross, in.Assumptions.IncomeTaxBPS)
				if x != nil {
					return Summary{}, nil, costTotals{}, x
				}
				cash, err = add(cash, gross-tax)
				if err != nil {
					return Summary{}, nil, costTotals{}, err
				}
				totals.taxes, err = add(totals.taxes, tax)
			case "PRINCIPAL", "RECOVERY":
				gross, x := mul(p.lots, e.AmountKopecks)
				if x != nil {
					return Summary{}, nil, costTotals{}, x
				}
				basis, x := mul(p.lots, p.basis)
				if x != nil {
					return Summary{}, nil, costTotals{}, x
				}
				gain, x := sub(gross, basis)
				if x != nil {
					return Summary{}, nil, costTotals{}, x
				}
				var tax int64
				if gain > 0 {
					tax, x = bpsCeil(gain, in.Assumptions.IncomeTaxBPS)
					if x != nil {
						return Summary{}, nil, costTotals{}, x
					}
				}
				cash, err = add(cash, gross-tax)
				if err != nil {
					return Summary{}, nil, costTotals{}, err
				}
				totals.taxes, err = add(totals.taxes, tax)
				if err != nil {
					return Summary{}, nil, costTotals{}, err
				}
				if e.Kind == "PRINCIPAL" {
					p.retired = true
					p.lots = 0
				}
				if e.Kind == "RECOVERY" {
					recovered[e.InstrumentRef], err = add(recovered[e.InstrumentRef], gross)
					if err != nil {
						return Summary{}, nil, costTotals{}, err
					}
					p.retired = true
					p.lots = 0
				}
			case "DEFAULT":
				p.defaulted = true
				basis, x := mul(p.lots, p.basis)
				if x != nil {
					return Summary{}, nil, costTotals{}, x
				}
				defaultBasis[e.InstrumentRef], err = add(defaultBasis[e.InstrumentRef], basis)
			case "DELIST", "RESTRUCTURE":
				// Keep the position. It needs a later executable mark or a sourced cash event.
			}
			if err != nil {
				return Summary{}, nil, costTotals{}, err
			}
		}
		var still []Order
		for _, o := range pending {
			if snap.At.Before(o.DecisionAt.Add(time.Duration(in.Assumptions.LatencySeconds) * time.Second)) {
				still = append(still, o)
				continue
			}
			if snap.At.After(o.DecisionAt.Add(time.Duration(in.Assumptions.LatencySeconds+in.Assumptions.MaxQuoteAgeSeconds) * time.Second)) {
				fills = append(fills, Fill{At: snap.At.UTC(), InstrumentRef: o.InstrumentRef, Side: o.Side, RequestedLots: o.Lots, Status: "MISSED", Reason: "EXECUTION_WINDOW_EXPIRED"})
				continue
			}
			fill, value, consumption, fee, tax, slip, err := execute(o, snap.At, quotes, capacities, positions, lifecycle, &cash, in.Assumptions)
			if err != nil {
				return Summary{}, nil, costTotals{}, err
			}
			fills = append(fills, fill)
			tradeValue, err = add(tradeValue, value)
			if err != nil {
				return Summary{}, nil, costTotals{}, err
			}
			for ptr, v := range map[*int64]int64{&totals.fees: fee, &totals.taxes: tax, &totals.slippage: slip} {
				*ptr, err = add(*ptr, v)
				if err != nil {
					return Summary{}, nil, costTotals{}, err
				}
			}
			if consumption > maxConsumption {
				maxConsumption = consumption
			}
		}
		pending = still
		pending = append(pending, orderByTime[snap.At.UnixNano()]...)
		if i == len(in.Observations)-1 {
			for _, o := range pending {
				fills = append(fills, Fill{At: snap.At, InstrumentRef: o.InstrumentRef, Side: o.Side, RequestedLots: o.Lots, Status: "MISSED", Reason: "NO_EXECUTION_OBSERVATION_AFTER_LATENCY"})
			}
		}
		nav := cash
		for ref, p := range positions {
			if p.lots == 0 {
				continue
			}
			if p.defaulted {
				continue
			}
			q, ok := quotes[ref]
			if !ok || !quoteFresh(q, snap.At, in.Assumptions.MaxQuoteAgeSeconds) {
				return Summary{}, nil, costTotals{}, fmt.Errorf("missing fresh bid mark for held instrument %s", ref)
			}
			capacity := capacities[ref]
			mark, err := liquidationValueWithCapacity(p.lots, p.basis, q, in.Assumptions, capacity.bidLots, capacity.turnoverLots)
			if err != nil {
				return Summary{}, nil, costTotals{}, err
			}
			nav, err = add(nav, mark)
			if err != nil {
				return Summary{}, nil, costTotals{}, err
			}
		}
		points = append(points, Point{At: snap.At.UTC(), NAVKopecks: nav})
	}
	for ref, basis := range defaultBasis {
		loss, err := sub(basis, recovered[ref])
		if err != nil {
			return Summary{}, nil, costTotals{}, err
		}
		if loss > 0 {
			totals.defaultLoss, err = add(totals.defaultLoss, loss)
			if err != nil {
				return Summary{}, nil, costTotals{}, err
			}
		}
	}
	return summarize(name, points, tradeValue, maxConsumption), fills, totals, nil
}

func execute(o Order, at time.Time, quotes map[string]Quote, capacities map[string]*quoteCapacity, positions map[string]*position, lifecycle map[string]string, cash *int64, a Assumptions) (Fill, int64, float64, int64, int64, int64, error) {
	f := Fill{At: at.UTC(), InstrumentRef: o.InstrumentRef, Side: o.Side, RequestedLots: o.Lots, Status: "MISSED"}
	if lifecycle[o.InstrumentRef] != "ACTIVE" {
		f.Reason = "INSTRUMENT_LIFECYCLE_BLOCKED"
		return f, 0, 0, 0, 0, 0, nil
	}
	if p := positions[o.InstrumentRef]; o.Side == "BUY" && p != nil && p.lots > 0 {
		f.Reason = "ADDITIONAL_TAX_LOT_UNSUPPORTED"
		return f, 0, 0, 0, 0, 0, nil
	}
	q, ok := quotes[o.InstrumentRef]
	if !ok || !quoteFresh(q, at, a.MaxQuoteAgeSeconds) {
		f.Reason = "NO_FRESH_EXECUTABLE_QUOTE"
		return f, 0, 0, 0, 0, 0, nil
	}
	capacity := capacities[o.InstrumentRef]
	depth, price := capacity.askLots, q.AskKopecks
	if o.Side == "SELL" {
		depth, price = capacity.bidLots, q.BidKopecks
	}
	lots := min(o.Lots, depth, capacity.turnoverLots)
	if o.Side == "SELL" {
		p := positions[o.InstrumentRef]
		if p == nil || p.defaulted || p.retired {
			lots = 0
		} else {
			lots = min(lots, p.lots)
		}
	}
	if lots == 0 {
		f.Reason = "NO_DEPTH_TURNOVER_OR_AVAILABLE_POSITION"
		return f, 0, 0, 0, 0, 0, nil
	}
	var err error
	slipPer, err := bpsCeil(price, a.SlippageBPS+a.ImpactBPS)
	if err != nil {
		return Fill{}, 0, 0, 0, 0, 0, err
	}
	if o.Side == "BUY" {
		price, err = add(price, slipPer)
	} else {
		price, err = sub(price, slipPer)
	}
	if err != nil || price <= 0 {
		return Fill{}, 0, 0, 0, 0, 0, errors.New("invalid executable price")
	}
	value, err := mul(lots, price)
	if err != nil {
		return Fill{}, 0, 0, 0, 0, 0, err
	}
	fee, err := bpsCeil(value, a.CommissionBPS)
	if err != nil {
		return Fill{}, 0, 0, 0, 0, 0, err
	}
	var tax int64
	if o.Side == "BUY" {
		cost, err := add(value, fee)
		if err != nil {
			return Fill{}, 0, 0, 0, 0, 0, err
		}
		if cost > *cash {
			f.Reason = "INSUFFICIENT_CASH_NO_BORROWING"
			return f, 0, 0, 0, 0, 0, nil
		}
		*cash, err = sub(*cash, cost)
		if err != nil {
			return Fill{}, 0, 0, 0, 0, 0, err
		}
		p := positions[o.InstrumentRef]
		if p == nil {
			positions[o.InstrumentRef] = &position{lots: lots, basis: price}
		} else if p.lots == 0 {
			p.lots = lots
			p.basis = price
		}
	} else {
		p := positions[o.InstrumentRef]
		basis, err := mul(lots, p.basis)
		if err != nil {
			return Fill{}, 0, 0, 0, 0, 0, err
		}
		gain, err := sub(value, basis)
		if err != nil {
			return Fill{}, 0, 0, 0, 0, 0, err
		}
		if gain > 0 {
			tax, err = bpsCeil(gain, a.IncomeTaxBPS)
			if err != nil {
				return Fill{}, 0, 0, 0, 0, 0, err
			}
		}
		net, err := sub(value, fee)
		if err != nil {
			return Fill{}, 0, 0, 0, 0, 0, err
		}
		net, err = sub(net, tax)
		if err != nil {
			return Fill{}, 0, 0, 0, 0, 0, err
		}
		*cash, err = add(*cash, net)
		if err != nil {
			return Fill{}, 0, 0, 0, 0, 0, err
		}
		p.lots -= lots
	}
	f.FilledLots, f.PriceKopecksLot, f.FeeKopecks, f.TaxKopecks = lots, price, fee, tax
	f.Status = "FILLED"
	if lots < o.Lots {
		f.Status = "PARTIAL"
		f.Reason = "DEPTH_OR_PARTICIPATION_LIMIT"
	}
	slip, err := mul(lots, slipPer)
	if err != nil {
		return Fill{}, 0, 0, 0, 0, 0, err
	}
	capacity.turnoverLots -= lots
	if o.Side == "BUY" {
		capacity.askLots -= lots
	} else {
		capacity.bidLots -= lots
	}
	consumption := float64(capacity.initialTurnoverLots-capacity.turnoverLots) / float64(q.TurnoverLots)
	return f, value, consumption, fee, tax, slip, nil
}

func accrueCash(cash int64, from, to time.Time, yieldBPS int64) (int64, error) {
	if yieldBPS == 0 {
		return cash, nil
	}
	seconds := int64(to.Sub(from).Seconds())
	if seconds < 0 {
		return 0, errors.New("negative accrual period")
	}
	v := new(big.Int).Mul(big.NewInt(cash), big.NewInt(yieldBPS))
	v.Mul(v, big.NewInt(seconds))
	v.Quo(v, big.NewInt(10000*365*24*60*60))
	interest, err := money(v)
	if err != nil {
		return 0, err
	}
	return add(cash, interest)
}

func summarize(name string, points []Point, tradeValue int64, consumption float64) Summary {
	s := Summary{Name: name, State: StateOK, Points: points}
	if len(points) < 2 || points[0].NAVKopecks <= 0 {
		s.State = StateUndefined
		return s
	}
	s.StartNAVKopecks, s.EndNAVKopecks = points[0].NAVKopecks, points[len(points)-1].NAVKopecks
	years := points[len(points)-1].At.Sub(points[0].At).Hours() / 24 / 365
	if years > 0 && s.EndNAVKopecks > 0 {
		s.AnnualizedNetReturn = Metric{State: StateOK, Value: math.Pow(float64(s.EndNAVKopecks)/float64(s.StartNAVKopecks), 1/years) - 1}
	} else {
		s.AnnualizedNetReturn = Metric{State: StateUndefined, Reason: "non-positive terminal wealth or period"}
	}
	peak := float64(points[0].NAVKopecks)
	var maxDD float64
	var returns []float64
	for i, p := range points {
		if float64(p.NAVKopecks) > peak {
			peak = float64(p.NAVKopecks)
		}
		if peak > 0 {
			dd := 1 - float64(p.NAVKopecks)/peak
			if dd > maxDD {
				maxDD = dd
			}
		}
		if i > 0 && points[i-1].NAVKopecks > 0 {
			returns = append(returns, float64(p.NAVKopecks)/float64(points[i-1].NAVKopecks)-1)
		}
	}
	s.MaximumDrawdown = Metric{State: StateOK, Value: maxDD, Reason: "observed snapshots only; intra-gap drawdown unknown"}
	daily := len(points) >= 21
	for i := 1; i < len(points); i++ {
		if points[i].At.Sub(points[i-1].At) != 24*time.Hour {
			daily = false
			break
		}
	}
	if daily {
		var mean, variance float64
		for _, v := range returns {
			mean += v
		}
		mean /= float64(len(returns))
		for _, v := range returns {
			variance += (v - mean) * (v - mean)
		}
		s.Volatility = Metric{State: StateOK, Value: math.Sqrt(variance/float64(len(returns)-1)) * math.Sqrt(365)}
	} else {
		s.Volatility = Metric{State: StateUndefined, Reason: "requires at least twenty consecutive daily returns"}
	}
	if daily {
		sorted := append([]float64(nil), returns...)
		sort.Float64s(sorted)
		count := len(sorted) / 20
		if count < 1 {
			count = 1
		}
		var tail float64
		for _, v := range sorted[:count] {
			tail += v
		}
		s.ExpectedShortfall = Metric{State: StateOK, Value: tail / float64(count)}
	} else {
		s.ExpectedShortfall = Metric{State: StateUndefined, Reason: "requires at least twenty comparable daily returns"}
	}
	s.DownsideCapture = Metric{State: StateUndefined, Reason: "requires matched down-market benchmark observations"}
	s.Calibration = Metric{State: StateUndefined, Reason: "no predeclared probabilistic forecasts"}
	s.StatisticalUncertainty = Metric{State: StateUndefined, Reason: "insufficient independent out-of-sample regimes"}
	s.Turnover = Metric{State: StateOK, Value: float64(tradeValue) / float64(s.StartNAVKopecks)}
	s.LiquidityConsumption = Metric{State: StateOK, Value: consumption}
	return s
}

func cashBenchmark(in Input) (Summary, error) {
	initial, err := initialNAV(in)
	if err != nil {
		return Summary{}, err
	}
	cash := initial
	points := make([]Point, 0, len(in.Observations))
	for i, s := range in.Observations {
		if i > 0 {
			cash, err = accrueCash(cash, in.Observations[i-1].At, s.At, in.Assumptions.CashYieldBPS)
			if err != nil {
				return Summary{}, err
			}
		}
		points = append(points, Point{At: s.At.UTC(), NAVKopecks: cash})
	}
	return summarize("CASH_PROXY", points, 0, 0), nil
}

func initialNAV(in Input) (int64, error) {
	nav := in.InitialCashKopecks
	quotes := map[string]Quote{}
	for _, q := range in.Observations[0].Quotes {
		quotes[q.InstrumentRef] = q
	}
	for _, h := range in.InitialHoldings {
		q, ok := quotes[h.InstrumentRef]
		if !ok || !quoteFresh(q, in.From, in.Assumptions.MaxQuoteAgeSeconds) {
			return 0, errors.New("initial holding lacks bid mark")
		}
		v, err := liquidationValue(h.Lots, h.TaxBasisKopecksLot, q, in.Assumptions)
		if err != nil {
			return 0, err
		}
		nav, err = add(nav, v)
		if err != nil {
			return 0, err
		}
	}
	return nav, nil
}

func liquidationValue(lots, basisPerLot int64, q Quote, a Assumptions) (int64, error) {
	capLots, err := bpsFloor(q.TurnoverLots, a.ParticipationBPS)
	if err != nil {
		return 0, err
	}
	return liquidationValueWithCapacity(lots, basisPerLot, q, a, q.BidDepthLots, capLots)
}

func liquidationValueWithCapacity(lots, basisPerLot int64, q Quote, a Assumptions, bidLots, turnoverCapLots int64) (int64, error) {
	if lots > bidLots || lots > turnoverCapLots {
		return 0, errors.New("held position exceeds executable bid capacity")
	}
	slip, err := bpsCeil(q.BidKopecks, a.SlippageBPS+a.ImpactBPS)
	if err != nil {
		return 0, err
	}
	price, err := sub(q.BidKopecks, slip)
	if err != nil || price <= 0 {
		return 0, errors.New("invalid liquidation price")
	}
	gross, err := mul(lots, price)
	if err != nil {
		return 0, err
	}
	fee, err := bpsCeil(gross, a.CommissionBPS)
	if err != nil {
		return 0, err
	}
	basis, err := mul(lots, basisPerLot)
	if err != nil {
		return 0, err
	}
	gain, err := sub(gross, basis)
	if err != nil {
		return 0, err
	}
	var tax int64
	if gain > 0 {
		tax, err = bpsCeil(gain, a.IncomeTaxBPS)
		if err != nil {
			return 0, err
		}
	}
	net, err := sub(gross, fee)
	if err != nil {
		return 0, err
	}
	return sub(net, tax)
}

func quoteFresh(q Quote, at time.Time, maxAgeSeconds int64) bool {
	maxAge := time.Duration(maxAgeSeconds) * time.Second
	return q.Available.visible(at) && at.Sub(q.Available.RetrievedAt) <= maxAge && at.Sub(q.Available.EffectiveAt) <= maxAge
}

func ofzBenchmark(in Input) (Summary, error) {
	initial, err := initialNAV(in)
	if err != nil {
		return Summary{}, err
	}
	var ofz Instrument
	for _, x := range in.Instruments {
		if x.Kind == "OFZ" {
			if ofz.Ref != "" {
				return Summary{}, errors.New("ambiguous OFZ benchmark")
			}
			ofz = x
		}
	}
	if ofz.Ref == "" {
		return Summary{}, errors.New("missing OFZ benchmark")
	}
	var weighted, bondCapital int64
	for _, h := range in.InitialHoldings {
		x := instrument(in.Instruments, h.InstrumentRef)
		q, exists := findQuote(in.Observations[0], h.InstrumentRef)
		if !exists {
			return Summary{}, errors.New("OFZ benchmark liquidation lacks quote")
		}
		v, e := liquidationValue(h.Lots, h.TaxBasisKopecksLot, q, in.Assumptions)
		if e != nil {
			return Summary{}, e
		}
		w, e := mul(v, x.DurationBPSYears)
		if e != nil {
			return Summary{}, e
		}
		weighted, e = add(weighted, w)
		if e != nil {
			return Summary{}, e
		}
		bondCapital, e = add(bondCapital, v)
		if e != nil {
			return Summary{}, e
		}
	}
	if bondCapital == 0 {
		return Summary{}, errors.New("duration-matched OFZ requires initial bond holdings")
	}
	startQuote, ok := findQuote(in.Observations[0], ofz.Ref)
	if !ok || !quoteFresh(startQuote, in.From, in.Assumptions.MaxQuoteAgeSeconds) {
		return Summary{}, errors.New("OFZ benchmark lacks opening quote")
	}
	liquidCash := initial
	for _, h := range in.InitialHoldings {
		q, exists := findQuote(in.Observations[0], h.InstrumentRef)
		if !exists {
			return Summary{}, errors.New("OFZ benchmark liquidation lacks quote")
		}
		capLots, e := bpsFloor(q.TurnoverLots, in.Assumptions.ParticipationBPS)
		if e != nil {
			return Summary{}, e
		}
		if h.Lots > q.BidDepthLots || h.Lots > capLots {
			return Summary{}, errors.New("OFZ benchmark liquidation exceeds executable capacity")
		}
	}
	price := startQuote.AskKopecks
	slip, e := bpsCeil(price, in.Assumptions.SlippageBPS+in.Assumptions.ImpactBPS)
	if e != nil {
		return Summary{}, e
	}
	price, e = add(price, slip)
	if e != nil {
		return Summary{}, e
	}
	lots := bondCapital / price
	var cost int64
	var openingFee int64
	for lots > 0 {
		value, x := mul(lots, price)
		if x != nil {
			return Summary{}, x
		}
		fee, x := bpsCeil(value, in.Assumptions.CommissionBPS)
		if x != nil {
			return Summary{}, x
		}
		cost, x = add(value, fee)
		if x != nil {
			return Summary{}, x
		}
		openingFee = fee
		if cost <= bondCapital {
			break
		}
		lots--
	}
	if lots <= 0 {
		return Summary{}, errors.New("OFZ benchmark lot unaffordable")
	}
	benchmarkExposure, e := mul(lots, price)
	if e != nil {
		return Summary{}, e
	}
	benchmarkDuration, e := mul(benchmarkExposure, ofz.DurationBPSYears)
	if e != nil {
		return Summary{}, e
	}
	if abs(weighted-benchmarkDuration)/initial > in.Assumptions.MaxOFZDurationGapBPSYears {
		return Summary{}, errors.New("OFZ benchmark portfolio duration mismatch after lot rounding")
	}
	capLots, e := bpsFloor(startQuote.TurnoverLots, in.Assumptions.ParticipationBPS)
	if e != nil {
		return Summary{}, e
	}
	if lots > startQuote.AskDepthLots || lots > capLots {
		return Summary{}, errors.New("OFZ benchmark purchase exceeds executable capacity")
	}
	openingLots := lots
	cash, e := sub(liquidCash, cost)
	if e != nil {
		return Summary{}, e
	}
	points := make([]Point, 0, len(in.Observations))
	for i, s := range in.Observations {
		if i == 0 {
			points = append(points, Point{At: s.At.UTC(), NAVKopecks: initial})
			continue
		}
		if i > 0 {
			cash, e = accrueCash(cash, in.Observations[i-1].At, s.At, in.Assumptions.CashYieldBPS)
			if e != nil {
				return Summary{}, e
			}
		}
		events := append([]Event(nil), s.Events...)
		sort.SliceStable(events, func(i, j int) bool { return eventPriority(events[i].Kind) < eventPriority(events[j].Kind) })
		for _, event := range events {
			if event.InstrumentRef != ofz.Ref {
				continue
			}
			if event.Kind == "COUPON" || event.Kind == "PRINCIPAL" {
				v, x := mul(lots, event.AmountKopecks)
				if x != nil {
					return Summary{}, x
				}
				if event.Kind == "COUPON" {
					tax, x := bpsCeil(v, in.Assumptions.IncomeTaxBPS)
					if x != nil {
						return Summary{}, x
					}
					v -= tax
				} else {
					basis, x := mul(lots, price)
					if x != nil {
						return Summary{}, x
					}
					gain, x := sub(v, basis)
					if x != nil {
						return Summary{}, x
					}
					if gain > 0 {
						tax, x := bpsCeil(gain, in.Assumptions.IncomeTaxBPS)
						if x != nil {
							return Summary{}, x
						}
						v, x = sub(v, tax)
						if x != nil {
							return Summary{}, x
						}
					}
				}
				cash, x = add(cash, v)
				if x != nil {
					return Summary{}, x
				}
				if event.Kind == "PRINCIPAL" {
					lots = 0
				}
			}
		}
		q, ok := findQuote(s, ofz.Ref)
		if lots > 0 && (!ok || !quoteFresh(q, s.At, in.Assumptions.MaxQuoteAgeSeconds)) {
			return Summary{}, errors.New("OFZ benchmark mark unavailable")
		}
		nav := cash
		if lots > 0 {
			v, x := liquidationValue(lots, price, q, in.Assumptions)
			if x != nil {
				return Summary{}, x
			}
			nav, x = add(nav, v)
			if x != nil {
				return Summary{}, x
			}
		}
		points = append(points, Point{At: s.At.UTC(), NAVKopecks: nav})
	}
	summary := summarize("DURATION_MATCHED_OFZ", points, cost, 0)
	summary.OpeningLots, summary.OpeningFeeKopecks = openingLots, openingFee
	return summary, nil
}

func findQuote(s Observation, ref string) (Quote, bool) {
	for _, q := range s.Quotes {
		if q.InstrumentRef == ref {
			return q, true
		}
	}
	return Quote{}, false
}
func instrument(xs []Instrument, ref string) Instrument {
	for _, x := range xs {
		if x.Ref == ref {
			return x
		}
	}
	return Instrument{}
}
func min(values ...int64) int64 {
	v := values[0]
	for _, x := range values[1:] {
		if x < v {
			v = x
		}
	}
	return v
}
func eventPriority(kind string) int {
	if kind == "COUPON" {
		return 0
	}
	return 1
}
func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
