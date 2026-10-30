// Package bond calculates fixed-rate RUB cash flows from explicit issue terms.
package bond

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"time"
)

type DayCount string

const (
	ACT365F DayCount = "ACT/365F"
	ACTACT  DayCount = "ACT/ACT"
	// Generic 30/360 has no verified market variant; its cash-flow arithmetic is research-only.
	Thirty360               DayCount = "30/360"
	Thirty360UnverifiedCode          = "DAY_COUNT_30_360_UNVERIFIED"
)

var ErrUnverifiedThirty360 = errors.New("30/360 market variant is unverified; price and yield analysis blocked")

// RequireAnalyticsDayCount keeps unverified accrual conventions out of priced analysis.
func RequireAnalyticsDayCount(convention DayCount) error {
	switch convention {
	case ACT365F, ACTACT:
		return nil
	case Thirty360:
		return ErrUnverifiedThirty360
	default:
		return errors.New("unsupported day-count convention")
	}
}

type BusinessDayConvention string

const (
	Unadjusted        BusinessDayConvention = "UNADJUSTED"
	Following         BusinessDayConvention = "FOLLOWING"
	Preceding         BusinessDayConvention = "PRECEDING"
	ModifiedFollowing BusinessDayConvention = "MODIFIED_FOLLOWING"
)

type Calendar struct {
	Version string
	// Days must cover every date considered by adjustment and settlement.
	Days map[string]bool
}

type PrincipalPayment struct {
	ID            string
	Date          time.Time
	AmountKopecks int64
}

type Offer struct {
	ID                       string
	Date                     time.Time
	Kind                     string // PUT or CALL; an offer is a scenario, not a certain payment.
	RedeemedPrincipalKopecks int64
	RedemptionKopecks        int64
	AdditionalCouponKopecks  int64
}

type Terms struct {
	InstrumentRef         string
	Currency              string
	FaceKopecks           int64
	CouponRateBPS         int64
	IssueDate             time.Time
	MaturityDate          time.Time
	CouponDates           []time.Time
	PrincipalPayments     []PrincipalPayment
	Offers                []Offer
	DayCount              DayCount
	BusinessDayConvention BusinessDayConvention
	Calendar              Calendar
	ExCouponBusinessDays  int
	Version               string
}

type CashFlow struct {
	ID            string    `json:"id"`
	Component     string    `json:"component"`
	AccrualStart  time.Time `json:"accrual_start,omitempty"`
	AccrualEnd    time.Time `json:"accrual_end,omitempty"`
	ContractDate  time.Time `json:"contract_date"`
	PaymentDate   time.Time `json:"payment_date"`
	AmountKopecks int64     `json:"amount_kopecks"`
}

type Quote struct {
	Side         string    `json:"side"`
	Convention   string    `json:"convention"` // CLEAN or DIRTY
	PriceKopecks int64     `json:"price_kopecks"`
	AsOf         time.Time `json:"as_of"`
	Source       string    `json:"source"`
}

type Metric struct {
	State  string  `json:"state"` // OK, UNDEFINED, AMBIGUOUS, UNSUPPORTED
	Value  float64 `json:"value,omitempty"`
	Reason string  `json:"reason,omitempty"`
}

type OfferYield struct {
	OfferID string `json:"offer_id"`
	Kind    string `json:"kind"`
	Yield   Metric `json:"yield"`
}

type Analysis struct {
	InstrumentRef         string       `json:"instrument_ref"`
	TermsVersion          string       `json:"terms_version"`
	CalendarVersion       string       `json:"calendar_version"`
	SettlementDate        time.Time    `json:"settlement_date"`
	Quote                 Quote        `json:"quote"`
	YieldMethod           string       `json:"yield_method"`
	AccruedKopecks        int64        `json:"accrued_kopecks"`
	CleanKopecks          int64        `json:"clean_kopecks"`
	DirtyKopecks          int64        `json:"dirty_kopecks"`
	CashFlows             []CashFlow   `json:"cash_flows"`
	BuyerCashFlows        []CashFlow   `json:"buyer_cash_flows"`
	ExcludedFromBuyer     []string     `json:"excluded_from_buyer,omitempty"`
	YTM                   Metric       `json:"ytm"`
	YTW                   Metric       `json:"ytw"`
	OfferYields           []OfferYield `json:"offer_yields"`
	MacaulayDurationYears Metric       `json:"macaulay_duration_years"`
	ModifiedDurationYears Metric       `json:"modified_duration_years"`
	ConvexityYearsSquared Metric       `json:"convexity_years_squared"`
}

func date(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

func dayKey(t time.Time) string { return date(t).Format("2006-01-02") }

func validDate(t time.Time) bool { return !t.IsZero() && t.Equal(date(t)) }

func (c Calendar) businessDay(t time.Time) (bool, error) {
	if c.Version == "" || c.Days == nil {
		return false, errors.New("versioned calendar required")
	}
	open, ok := c.Days[dayKey(t)]
	if !ok {
		return false, fmt.Errorf("calendar coverage missing for %s", dayKey(t))
	}
	return open, nil
}

func (c Calendar) IsBusinessDay(t time.Time) (bool, error) { return c.businessDay(t) }

func (c Calendar) adjust(t time.Time, convention BusinessDayConvention) (time.Time, error) {
	if convention == Unadjusted {
		return date(t), nil
	}
	open, err := c.businessDay(t)
	if err != nil || open {
		return date(t), err
	}
	step := 1
	if convention == Preceding {
		step = -1
	}
	find := func(direction int) (time.Time, error) {
		for n, d := 0, date(t); n < 14; n++ {
			d = d.AddDate(0, 0, direction)
			open, err := c.businessDay(d)
			if err != nil {
				return time.Time{}, err
			}
			if open {
				return d, nil
			}
		}
		return time.Time{}, errors.New("business-day adjustment exceeds 14 days")
	}
	d, err := find(step)
	if err != nil {
		return time.Time{}, err
	}
	if convention == ModifiedFollowing && d.Month() != date(t).Month() {
		return find(-1)
	}
	return d, nil
}

// AdjustForProjection exposes the same dated-payment convention to horizon models.
func (c Calendar) AdjustForProjection(t time.Time, convention BusinessDayConvention) (time.Time, error) {
	return c.adjust(t, convention)
}

func (c Calendar) SettlementDate(tradeDate time.Time, lag int) (time.Time, error) {
	if !validDate(tradeDate) || lag < 0 || lag > 10 {
		return time.Time{}, errors.New("invalid settlement input")
	}
	if lag == 0 {
		return date(tradeDate), nil
	}
	d := date(tradeDate)
	for n := 0; n < lag; {
		d = d.AddDate(0, 0, 1)
		open, err := c.businessDay(d)
		if err != nil {
			return time.Time{}, err
		}
		if open {
			n++
		}
	}
	return d, nil
}

func daysBetween(start, end time.Time) int64 { return int64(date(end).Sub(date(start)).Hours() / 24) }

func yearFraction(start, end time.Time, convention DayCount) (*big.Rat, error) {
	start, end = date(start), date(end)
	if !end.After(start) {
		return nil, errors.New("non-positive accrual period")
	}
	switch convention {
	case ACT365F:
		return big.NewRat(daysBetween(start, end), 365), nil
	case ACTACT:
		total := new(big.Rat)
		for cursor := start; cursor.Before(end); {
			next := time.Date(cursor.Year()+1, 1, 1, 0, 0, 0, 0, time.UTC)
			if next.After(end) {
				next = end
			}
			denom := int64(365)
			if leap(cursor.Year()) {
				denom = 366
			}
			total.Add(total, big.NewRat(daysBetween(cursor, next), denom))
			cursor = next
		}
		return total, nil
	case Thirty360:
		d1, d2 := start.Day(), end.Day()
		if d1 > 30 {
			d1 = 30
		}
		if d2 > 30 && d1 == 30 {
			d2 = 30
		}
		days := (end.Year()-start.Year())*360 + (int(end.Month())-int(start.Month()))*30 + d2 - d1
		return big.NewRat(int64(days), 360), nil
	default:
		return nil, errors.New("unsupported day-count convention")
	}
}

func leap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func roundRat(v *big.Rat) (int64, error) {
	// Cash-flow components round half away from zero to one kopeck.
	n := new(big.Int).Set(v.Num())
	d := v.Denom()
	sign := n.Sign()
	n.Abs(n)
	q, rem := new(big.Int).QuoRem(n, d, new(big.Int))
	if new(big.Int).Mul(rem, big.NewInt(2)).Cmp(d) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if sign < 0 {
		q.Neg(q)
	}
	if !q.IsInt64() {
		return 0, errors.New("money overflow")
	}
	return q.Int64(), nil
}

func couponAmount(principal, bps int64, fraction *big.Rat) (int64, error) {
	v := new(big.Rat).Mul(big.NewRat(principal, 1), big.NewRat(bps, 10000))
	v.Mul(v, fraction)
	return roundRat(v)
}

func Validate(t Terms) error {
	if t.InstrumentRef == "" || t.Version == "" || t.Currency != "RUB" || t.FaceKopecks <= 0 || t.CouponRateBPS < 0 || !validDate(t.IssueDate) || !validDate(t.MaturityDate) || !t.MaturityDate.After(t.IssueDate) || len(t.CouponDates) == 0 || len(t.PrincipalPayments) == 0 || t.ExCouponBusinessDays < 0 {
		return errors.New("incomplete or unsupported fixed-rate RUB terms")
	}
	if t.DayCount != ACT365F && t.DayCount != ACTACT && t.DayCount != Thirty360 {
		return errors.New("unsupported day-count convention")
	}
	if t.BusinessDayConvention != Unadjusted && t.BusinessDayConvention != Following && t.BusinessDayConvention != Preceding && t.BusinessDayConvention != ModifiedFollowing {
		return errors.New("unsupported business-day convention")
	}
	if t.BusinessDayConvention != Unadjusted && t.Calendar.Version == "" {
		return errors.New("calendar version required")
	}
	prior := t.IssueDate
	for _, d := range t.CouponDates {
		if !validDate(d) || !d.After(prior) || d.After(t.MaturityDate) {
			return errors.New("invalid coupon chronology")
		}
		prior = d
	}
	if !prior.Equal(t.MaturityDate) {
		return errors.New("final coupon period must end at maturity")
	}
	var total int64
	seen := make(map[string]bool)
	for _, p := range t.PrincipalPayments {
		if p.ID == "" || seen[p.ID] || !validDate(p.Date) || !p.Date.After(t.IssueDate) || p.Date.After(t.MaturityDate) || p.AmountKopecks <= 0 || p.AmountKopecks > t.FaceKopecks-total {
			return errors.New("invalid principal schedule")
		}
		seen[p.ID] = true
		total += p.AmountKopecks
	}
	if total != t.FaceKopecks {
		return errors.New("principal schedule does not redeem face value")
	}
	for _, o := range t.Offers {
		if o.ID == "" || seen[o.ID] || (o.Kind != "PUT" && o.Kind != "CALL") || !validDate(o.Date) || !o.Date.After(t.IssueDate) || !o.Date.Before(t.MaturityDate) || o.RedemptionKopecks <= 0 || o.RedeemedPrincipalKopecks < 0 || o.AdditionalCouponKopecks < 0 {
			return errors.New("invalid offer")
		}
		seen[o.ID] = true
	}
	return nil
}

func CashFlows(t Terms) ([]CashFlow, error) {
	if err := Validate(t); err != nil {
		return nil, err
	}
	principal := append([]PrincipalPayment(nil), t.PrincipalPayments...)
	sort.Slice(principal, func(i, j int) bool {
		if principal[i].Date.Equal(principal[j].Date) {
			return principal[i].ID < principal[j].ID
		}
		return principal[i].Date.Before(principal[j].Date)
	})
	var flows []CashFlow
	outstanding := t.FaceKopecks
	prev := t.IssueDate
	pi := 0
	for i, couponDate := range t.CouponDates {
		// Principal paid on a coupon date accrues through that coupon period.
		if pi < len(principal) && principal[pi].Date.Before(couponDate) && principal[pi].Date.After(prev) {
			return nil, errors.New("mid-period amortization requires an explicit coupon boundary")
		}
		fraction, err := yearFraction(prev, couponDate, t.DayCount)
		if err != nil {
			return nil, err
		}
		coupon, err := couponAmount(outstanding, t.CouponRateBPS, fraction)
		if err != nil {
			return nil, err
		}
		paid, err := t.Calendar.adjust(couponDate, t.BusinessDayConvention)
		if err != nil {
			return nil, err
		}
		flows = append(flows, CashFlow{ID: fmt.Sprintf("coupon-%d", i+1), Component: "COUPON", AccrualStart: prev, AccrualEnd: couponDate, ContractDate: couponDate, PaymentDate: paid, AmountKopecks: coupon})
		for pi < len(principal) && principal[pi].Date.Equal(couponDate) {
			p := principal[pi]
			flows = append(flows, CashFlow{ID: p.ID, Component: "PRINCIPAL", ContractDate: p.Date, PaymentDate: paid, AmountKopecks: p.AmountKopecks})
			outstanding -= p.AmountKopecks
			pi++
		}
		prev = couponDate
	}
	if pi != len(principal) || outstanding != 0 {
		return nil, errors.New("principal event is not on a coupon boundary")
	}
	return flows, nil
}

func Accrued(t Terms, settlement time.Time) (int64, error) {
	if err := Validate(t); err != nil {
		return 0, err
	}
	if !validDate(settlement) {
		return 0, errors.New("settlement date required")
	}
	if !settlement.After(t.IssueDate) || !settlement.Before(t.MaturityDate) {
		return 0, nil
	}
	principal := t.FaceKopecks
	prev := t.IssueDate
	for _, end := range t.CouponDates {
		if !settlement.Before(end) {
			for _, p := range t.PrincipalPayments {
				if p.Date.Equal(end) {
					principal -= p.AmountKopecks
				}
			}
			prev = end
			continue
		}
		if settlement.Equal(prev) {
			return 0, nil
		}
		frac, err := yearFraction(prev, settlement, t.DayCount)
		if err != nil {
			return 0, err
		}
		accrued, err := couponAmount(principal, t.CouponRateBPS, frac)
		if err != nil {
			return 0, err
		}
		if t.ExCouponBusinessDays > 0 {
			ex := end
			for n := 0; n < t.ExCouponBusinessDays; {
				ex = ex.AddDate(0, 0, -1)
				open, err := t.Calendar.businessDay(ex)
				if err != nil {
					return 0, err
				}
				if open {
					n++
				}
			}
			if !settlement.Before(ex) {
				full, err := yearFraction(prev, end, t.DayCount)
				if err != nil {
					return 0, err
				}
				amount, err := couponAmount(principal, t.CouponRateBPS, full)
				if err != nil {
					return 0, err
				}
				accrued -= amount
			}
		}
		return accrued, nil
	}
	return 0, nil
}

func Yield(flows []CashFlow, settlement time.Time, dirtyKopecks int64) Metric {
	if dirtyKopecks <= 0 {
		return Metric{State: "UNDEFINED", Reason: "non-positive dirty price"}
	}
	var dated []struct{ years, amount float64 }
	for _, f := range flows {
		if f.PaymentDate.After(settlement) {
			if f.AmountKopecks < 0 {
				return Metric{State: "UNSUPPORTED", Reason: "negative contractual cash flow"}
			}
			if f.AmountKopecks > 0 {
				dated = append(dated, struct{ years, amount float64 }{float64(daysBetween(settlement, f.PaymentDate)) / 365, float64(f.AmountKopecks)})
			}
		}
	}
	if len(dated) == 0 {
		return Metric{State: "UNDEFINED", Reason: "no future cash flows"}
	}
	pv := func(rate float64) float64 {
		var sum float64
		for _, f := range dated {
			sum += f.amount / math.Pow(1+rate, f.years)
		}
		return sum
	}
	lo, hi := -0.999999, 100.0
	if pv(lo) < float64(dirtyKopecks) || pv(hi) > float64(dirtyKopecks) {
		return Metric{State: "UNDEFINED", Reason: "yield root outside configured bounds"}
	}
	for i := 0; i < 250; i++ {
		mid := (lo + hi) / 2
		if pv(mid) > float64(dirtyKopecks) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return Metric{State: "OK", Value: (lo + hi) / 2}
}

func couponEntitled(t Terms, flow CashFlow, settlement time.Time) (bool, error) {
	if flow.Component != "COUPON" || !flow.PaymentDate.After(settlement) {
		return true, nil
	}
	if !settlement.Before(flow.ContractDate) {
		return false, nil
	}
	if t.ExCouponBusinessDays == 0 {
		return true, nil
	}
	ex := flow.ContractDate
	for n := 0; n < t.ExCouponBusinessDays; {
		ex = ex.AddDate(0, 0, -1)
		open, err := t.Calendar.businessDay(ex)
		if err != nil {
			return false, err
		}
		if open {
			n++
		}
	}
	return settlement.Before(ex), nil
}

// BuyerFlows keeps contractual dates for audit while excluding coupons the buyer cannot receive.
func BuyerFlows(t Terms, settlement time.Time) ([]CashFlow, []CashFlow, []string, error) {
	flows, err := CashFlows(t)
	if err != nil {
		return nil, nil, nil, err
	}
	if !validDate(settlement) {
		return nil, nil, nil, errors.New("settlement date required")
	}
	buyer := make([]CashFlow, 0, len(flows))
	excluded := []string{}
	for _, f := range flows {
		entitled, err := couponEntitled(t, f, settlement)
		if err != nil {
			return nil, nil, nil, err
		}
		if !entitled {
			excluded = append(excluded, f.ID)
			continue
		}
		if f.PaymentDate.After(settlement) {
			buyer = append(buyer, f)
		}
	}
	return flows, buyer, excluded, nil
}

func Analyze(t Terms, quote Quote, settlement time.Time) (Analysis, error) {
	if err := RequireAnalyticsDayCount(t.DayCount); err != nil {
		return Analysis{}, err
	}
	flows, buyerFlows, excluded, err := BuyerFlows(t, settlement)
	if err != nil {
		return Analysis{}, err
	}
	if !validDate(settlement) || quote.Source == "" || quote.AsOf.IsZero() || quote.PriceKopecks <= 0 || (quote.Convention != "CLEAN" && quote.Convention != "DIRTY") || (quote.Side != "ASK" && quote.Side != "BID") {
		return Analysis{}, errors.New("incomplete quote or settlement")
	}
	if settlement.Before(t.IssueDate) || !settlement.Before(t.MaturityDate) {
		return Analysis{}, errors.New("settlement outside bond life")
	}
	accrued, err := Accrued(t, settlement)
	if err != nil {
		return Analysis{}, err
	}
	a := Analysis{InstrumentRef: t.InstrumentRef, TermsVersion: t.Version, CalendarVersion: t.Calendar.Version, SettlementDate: settlement, Quote: quote, YieldMethod: "annual effective ACT/365 discounted cash flows; may differ from exchange display", AccruedKopecks: accrued, CashFlows: flows, BuyerCashFlows: buyerFlows, ExcludedFromBuyer: excluded}
	if quote.Convention == "CLEAN" {
		a.CleanKopecks = quote.PriceKopecks
		if accrued > math.MaxInt64-a.CleanKopecks {
			return Analysis{}, errors.New("price overflow")
		}
		a.DirtyKopecks = a.CleanKopecks + accrued
	} else {
		a.DirtyKopecks = quote.PriceKopecks
		a.CleanKopecks = a.DirtyKopecks - accrued
	}
	if a.CleanKopecks <= 0 || a.DirtyKopecks <= 0 {
		return Analysis{}, errors.New("non-positive clean or dirty price")
	}
	a.YTM = Yield(buyerFlows, settlement, a.DirtyKopecks)
	a.YTW = a.YTM
	for _, offer := range t.Offers {
		if !offer.Date.After(settlement) {
			continue
		}
		var scenario []CashFlow
		var principalPaid int64
		for _, f := range flows {
			if f.Component == "PRINCIPAL" && !f.ContractDate.After(settlement) {
				principalPaid += f.AmountKopecks
			}
		}
		for _, f := range buyerFlows {
			if f.ContractDate.After(offer.Date) {
				continue
			}
			scenario = append(scenario, f)
			if f.Component == "PRINCIPAL" {
				principalPaid += f.AmountKopecks
			}
		}
		remaining := t.FaceKopecks - principalPaid
		redeemed := offer.RedeemedPrincipalKopecks
		if redeemed == 0 && offer.RedemptionKopecks == remaining {
			redeemed = remaining
		}
		if redeemed != remaining {
			return Analysis{}, errors.New("offer scenario requires full outstanding redemption")
		}
		paid, err := t.Calendar.adjust(offer.Date, t.BusinessDayConvention)
		if err != nil {
			return Analysis{}, err
		}
		scenario = append(scenario, CashFlow{ID: offer.ID, Component: "OFFER_REDEMPTION", ContractDate: offer.Date, PaymentDate: paid, AmountKopecks: offer.RedemptionKopecks + offer.AdditionalCouponKopecks})
		y := Yield(scenario, settlement, a.DirtyKopecks)
		a.OfferYields = append(a.OfferYields, OfferYield{OfferID: offer.ID, Kind: offer.Kind, Yield: y})
		if offer.Kind != "CALL" {
			continue
		}
		if y.State != "OK" {
			a.YTW = Metric{State: "UNDEFINED", Reason: "offer yield unavailable"}
		} else if a.YTW.State == "OK" && y.Value < a.YTW.Value {
			a.YTW = y
		}
	}
	if len(a.OfferYields) > 0 {
		a.YTM.Reason = "contractual maturity path; option exercise is uncertain"
		a.YTW.Reason = "minimum of contractual maturity and issuer-call scenarios; exercise is uncertain"
	}
	if a.YTM.State != "OK" {
		a.MacaulayDurationYears = Metric{State: "UNDEFINED", Reason: "YTM unavailable"}
		a.ModifiedDurationYears = a.MacaulayDurationYears
		a.ConvexityYearsSquared = a.MacaulayDurationYears
		return a, nil
	}
	var pv, weighted, convex float64
	for _, f := range buyerFlows {
		if !f.PaymentDate.After(settlement) || f.AmountKopecks <= 0 {
			continue
		}
		years := float64(daysBetween(settlement, f.PaymentDate)) / 365
		value := float64(f.AmountKopecks) / math.Pow(1+a.YTM.Value, years)
		pv += value
		weighted += years * value
		convex += years * (years + 1) * value / math.Pow(1+a.YTM.Value, 2)
	}
	a.MacaulayDurationYears = Metric{State: "OK", Value: weighted / pv}
	a.ModifiedDurationYears = Metric{State: "OK", Value: weighted / pv / (1 + a.YTM.Value)}
	a.ConvexityYearsSquared = Metric{State: "OK", Value: convex / pv}
	return a, nil
}
