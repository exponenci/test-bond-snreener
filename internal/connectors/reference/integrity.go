package reference

import "encoding/json"

func snapshotSeal(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return hash(data)
}

// IntegrityOK detects in-process mutation of an offline fixture projection.
func (s MOEXSnapshot) IntegrityOK() bool {
	if s.seal == "" || snapshotSeal(s) != s.seal {
		return false
	}
	for _, page := range s.RawPages {
		if hash(page.raw) != page.ResponseSHA256 {
			return false
		}
	}
	return true
}

func (s CurveSeries) IntegrityOK() bool {
	if s.seal == "" || snapshotSeal(s) != s.seal {
		return false
	}
	for _, row := range s.Observations {
		if hash(row.raw) != row.SourceExcerptSHA256 {
			return false
		}
	}
	return true
}
