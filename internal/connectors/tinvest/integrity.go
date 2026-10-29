package tinvest

import "encoding/json"

func snapshotSeal(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return digest(data)
}

// IntegrityOK detects in-process mutation of an offline parser result.
// It is neither a provider signature nor a live-data validation.
func (s Snapshot) IntegrityOK() bool {
	if s.seal == "" || snapshotSeal(s) != s.seal {
		return false
	}
	for _, page := range s.RawPages {
		if digest(page.raw) != page.ResponseSHA256 {
			return false
		}
	}
	return true
}

func (s BondMarketSnapshot) IntegrityOK() bool {
	if s.seal == "" || snapshotSeal(s) != s.seal {
		return false
	}
	for _, page := range s.RawPages {
		if digest(page.raw) != page.ResponseSHA256 {
			return false
		}
	}
	return true
}
