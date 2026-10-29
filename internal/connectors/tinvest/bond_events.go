package tinvest

import (
	"encoding/json"
	"time"
)

func requiredDate(s string) (time.Time, error) {
	d, err := optionalDate(s)
	if err != nil || d == nil {
		return time.Time{}, ErrUnsafeData
	}
	return *d, nil
}

func parseCoupons(raw []byte, figi string, page RawPage) ([]CouponFact, error) {
	var v struct {
		Events []struct {
			FIGI   string          `json:"figi"`
			Date   string          `json:"couponDate"`
			Number json.RawMessage `json:"couponNumber"`
			Type   string          `json:"couponType"`
			Pay    json.RawMessage `json:"payOneBond"`
			Fix    string          `json:"fixDate"`
			Start  string          `json:"couponStartDate"`
			End    string          `json:"couponEndDate"`
		} `json:"events"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Events == nil {
		return nil, ErrUnsafeData
	}
	out := make([]CouponFact, 0, len(v.Events))
	for _, item := range v.Events {
		d, err := requiredDate(item.Date)
		if err != nil || item.FIGI != figi || item.Type == "" {
			return nil, ErrUnsafeData
		}
		n, err := parseInt(item.Number)
		if err != nil || n < 0 {
			return nil, ErrUnsafeData
		}
		fix, err := optionalDate(item.Fix)
		if err != nil {
			return nil, err
		}
		start, err := optionalDate(item.Start)
		if err != nil {
			return nil, err
		}
		end, err := optionalDate(item.End)
		if err != nil {
			return nil, err
		}
		c := CouponFact{FIGI: figi, Number: n, Date: d, Type: item.Type, FixDate: fix, PeriodStart: start, PeriodEnd: end, Lineage: pageLineage(page)}
		c.Lineage.EffectiveAt = &c.Date
		c.Lineage.TimeQuality = "SCHEDULED_EVENT_NO_PUBLICATION"
		if len(item.Pay) != 0 {
			m, err := parseMoney(item.Pay)
			if err != nil {
				return nil, err
			}
			c.PayOneBond = &m
		}
		out = append(out, c)
	}
	return out, nil
}

func parseEvents(raw []byte, uid, figi string, page RawPage) ([]BondEventFact, error) {
	var v struct {
		Events []struct {
			InstrumentID  string          `json:"instrumentId"`
			Number        json.RawMessage `json:"eventNumber"`
			Date          string          `json:"eventDate"`
			Type          string          `json:"eventType"`
			OperationType string          `json:"operationType"`
			PayDate       string          `json:"payDate"`
			RealPayDate   string          `json:"realPayDate"`
			DefaultDate   string          `json:"defaultDate"`
			Execution     string          `json:"execution"`
			PayOneBond    json.RawMessage `json:"payOneBond"`
			Value         json.RawMessage `json:"value"`
		} `json:"events"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Events == nil {
		return nil, ErrUnsafeData
	}
	out := make([]BondEventFact, 0, len(v.Events))
	for _, item := range v.Events {
		if (item.InstrumentID != uid && item.InstrumentID != figi) || item.Type == "" {
			return nil, ErrUnsafeData
		}
		n, err := parseInt(item.Number)
		if err != nil || n < 0 {
			return nil, ErrUnsafeData
		}
		d, err := requiredDate(item.Date)
		if err != nil {
			return nil, err
		}
		pay, err := optionalDate(item.PayDate)
		if err != nil {
			return nil, err
		}
		realPay, err := optionalDate(item.RealPayDate)
		if err != nil {
			return nil, err
		}
		defaultAt, err := optionalDate(item.DefaultDate)
		if err != nil {
			return nil, err
		}
		e := BondEventFact{InstrumentID: item.InstrumentID, Number: n, Type: item.Type, OperationType: item.OperationType, EventDate: d, PayDate: pay, RealPayDate: realPay, DefaultDate: defaultAt, Execution: item.Execution, Lineage: pageLineage(page)}
		e.Lineage.EffectiveAt = &e.EventDate
		e.Lineage.TimeQuality = "BOND_EVENT_NO_PUBLICATION"
		if len(item.PayOneBond) != 0 {
			m, err := parseMoney(item.PayOneBond)
			if err != nil {
				return nil, err
			}
			e.PayOneBond = &m
		}
		if len(item.Value) != 0 {
			q, err := parseQuote(item.Value)
			if err != nil {
				return nil, err
			}
			e.ValueNanos = &q
		}
		out = append(out, e)
	}
	return out, nil
}

func parseAccrued(raw []byte, page RawPage) ([]AccruedFact, error) {
	var v struct {
		AccruedInterests []struct {
			Date    string          `json:"date"`
			Value   json.RawMessage `json:"value"`
			Nominal json.RawMessage `json:"nominal"`
		} `json:"accruedInterests"`
	}
	if json.Unmarshal(raw, &v) != nil || v.AccruedInterests == nil {
		return nil, ErrUnsafeData
	}
	out := make([]AccruedFact, 0, len(v.AccruedInterests))
	for _, item := range v.AccruedInterests {
		d, err := requiredDate(item.Date)
		if err != nil {
			return nil, err
		}
		value, err := parseQuote(item.Value)
		if err != nil {
			return nil, err
		}
		nominal, err := parseQuote(item.Nominal)
		if err != nil || nominal <= 0 {
			return nil, ErrUnsafeData
		}
		a := AccruedFact{Date: d, ValueNanos: value, NominalNanos: nominal, Lineage: pageLineage(page)}
		a.Lineage.EffectiveAt = &a.Date
		a.Lineage.TimeQuality = "PROVIDER_ACCRUAL_DATE_NO_PUBLICATION"
		out = append(out, a)
	}
	return out, nil
}
