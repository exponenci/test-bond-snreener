package proposal

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/big"
	"reflect"
	"sort"
)

// Selection enumerates one-lot candidates only; it is not a multi-trade solver.
type Selection struct {
	Version                  string
	InputSetSHA256           string
	ProvenanceState          string
	ReasonCodes              []string
	NoTradeSelected          bool
	SelectedInstrumentRef    string
	Selected                 Result
	GreedyGrossInstrumentRef string
	GreedyGrossPolicyPass    bool
	Compared                 []Result
}

func SelectBestOneLot(inputs []Input) (Selection, error) {
	if len(inputs) == 0 {
		sum := sha256.Sum256([]byte(Version + ":NO_CANDIDATES"))
		return Selection{Version: Version, InputSetSHA256: hex.EncodeToString(sum[:]), ProvenanceState: "NO_INPUT_SNAPSHOT", ReasonCodes: []string{"NO_CANDIDATES"}, NoTradeSelected: true}, nil
	}
	if len(inputs) > 1000 {
		return Selection{}, errors.New("one-lot enumeration limit exceeded")
	}
	first := inputs[0]
	seen := map[string]bool{}
	result := Selection{Version: Version, ProvenanceState: "INPUT_SNAPSHOT_PINNED", NoTradeSelected: true}
	var grossBest *big.Int
	var netBest int64
	for _, in := range inputs {
		if !reflect.DeepEqual(in.Current, first.Current) || in.Limits != first.Limits || in.CurrentFutureCostsKopecks != first.CurrentFutureCostsKopecks || in.CostModelRef != first.CostModelRef || !reflect.DeepEqual(in.Alternatives, first.Alternatives) {
			return Selection{}, errors.New("candidate set mixes decision snapshots or policy")
		}
		if seen[in.Trade.InstrumentRef] {
			return Selection{}, errors.New("duplicate candidate instrument")
		}
		seen[in.Trade.InstrumentRef] = true
		r, err := Evaluate(in)
		if err != nil {
			return Selection{}, err
		}
		result.Compared = append(result.Compared, r)
		gross := new(big.Int).Sub(big.NewInt(r.Proposed.BaseTerminalGrossKopecks), big.NewInt(r.Current.BaseTerminalGrossKopecks))
		if grossBest == nil || gross.Cmp(grossBest) > 0 || gross.Cmp(grossBest) == 0 && in.Trade.InstrumentRef < result.GreedyGrossInstrumentRef {
			grossBest = gross
			result.GreedyGrossInstrumentRef = in.Trade.InstrumentRef
			result.GreedyGrossPolicyPass = r.PolicyPass
		}
		if r.PolicyPass && r.ImprovementKopecks > 0 && (result.NoTradeSelected || r.ImprovementKopecks > netBest || r.ImprovementKopecks == netBest && in.Trade.InstrumentRef < result.SelectedInstrumentRef) {
			result.NoTradeSelected = false
			result.SelectedInstrumentRef = in.Trade.InstrumentRef
			result.Selected = r
			netBest = r.ImprovementKopecks
		}
	}
	sort.Slice(result.Compared, func(i, j int) bool {
		return result.Compared[i].TradeInstrumentRef < result.Compared[j].TradeInstrumentRef
	})
	h := sha256.New()
	h.Write([]byte(Version))
	for _, r := range result.Compared {
		h.Write([]byte(r.InputSHA256))
	}
	result.InputSetSHA256 = hex.EncodeToString(h.Sum(nil))
	return result, nil
}
