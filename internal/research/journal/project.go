package journal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
)

type Query struct {
	IssuerRef   string    `json:"issuer_ref"`
	AsOf        time.Time `json:"as_of"`
	EffectiveAt time.Time `json:"effective_at"`
}

type SearchStatus struct {
	TaskID  string `json:"task_id"`
	Outcome string `json:"outcome"`
}

type SelectedClaim struct {
	Claim          Claim    `json:"claim"`
	ArtifactSHA256 string   `json:"artifact_sha256"`
	Chain          []string `json:"chain"`
}

type Report struct {
	Version       string          `json:"version"`
	State         string          `json:"state"`
	DecisionReady bool            `json:"decision_ready"`
	Query         Query           `json:"query"`
	InputSHA256   string          `json:"input_sha256"`
	Digest        string          `json:"digest"`
	Search        []SearchStatus  `json:"search"`
	Selected      []SelectedClaim `json:"selected"`
	Gaps          []string        `json:"gaps"`
}

func (r Report) String() string       { return "ResearchReport{synthetic_evidence:REDACTED}" }
func (r Report) GoString() string     { return r.String() }
func (r Report) LogValue() slog.Value { return slog.StringValue(r.String()) }

type visibleInput struct {
	Grants      []Grant      `json:"grants"`
	Revocations []Revocation `json:"revocations"`
	Tasks       []Task       `json:"tasks"`
	Attempts    []Attempt    `json:"attempts"`
	Artifacts   []Artifact   `json:"artifacts"`
	Claims      []Claim      `json:"claims"`
	Reviews     []Review     `json:"reviews"`
}

func hashJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return digest(b), nil
}

func (s snapshot) visible(q Query) (snapshot, visibleInput, error) {
	var v snapshot
	for _, g := range s.grants {
		if g.Scope.IssuerRef == q.IssuerRef && !g.ReviewedAt.After(q.AsOf) {
			if !validEvidence(g.Terms, g.ReviewedAt) || !validEvidence(g.Robots, g.ReviewedAt) {
				return snapshot{}, visibleInput{}, errors.New("synthetic policy evidence integrity failure")
			}
			v.grants = append(v.grants, g)
		}
	}
	grantIDs := map[string]bool{}
	for _, g := range v.grants {
		grantIDs[g.ID] = true
	}
	for _, r := range s.revocations {
		if grantIDs[r.GrantID] && !r.ReviewedAt.After(q.AsOf) {
			v.revocations = append(v.revocations, r)
		}
	}
	for _, t := range s.tasks {
		if t.Scope.IssuerRef == q.IssuerRef && !t.PlannedAt.After(q.AsOf) {
			v.tasks = append(v.tasks, t)
		}
	}
	taskIDs := map[string]bool{}
	for _, t := range v.tasks {
		taskIDs[t.ID] = true
	}
	for _, a := range s.attempts {
		if taskIDs[a.TaskID] && !a.At.After(q.AsOf) {
			v.attempts = append(v.attempts, a)
		}
	}
	for _, a := range s.artifacts {
		if taskIDs[a.TaskID] && !a.PublishedAt.After(q.AsOf) && !a.RetrievedAt.After(q.AsOf) {
			if digest(a.raw) != a.SHA256 {
				return snapshot{}, visibleInput{}, errors.New("synthetic artifact integrity failure")
			}
			v.artifacts = append(v.artifacts, a)
		}
	}
	artifactIDs := map[string]bool{}
	for _, a := range v.artifacts {
		artifactIDs[a.ID] = true
	}
	for _, c := range s.claims {
		if artifactIDs[c.ArtifactID] && !c.PublishedAt.After(q.AsOf) && !c.RetrievedAt.After(q.AsOf) {
			var a artifactEntry
			for _, candidate := range v.artifacts {
				if candidate.ID == c.ArtifactID {
					a = candidate
					break
				}
			}
			if c.ByteStart < 0 || c.ByteEnd <= c.ByteStart || c.ByteEnd > len(a.raw) ||
				!bytes.Equal(a.raw[c.ByteStart:c.ByteEnd], []byte(c.Value)) ||
				c.Location != fmt.Sprintf("byte:%d-%d", c.ByteStart, c.ByteEnd) {
				return snapshot{}, visibleInput{}, errors.New("synthetic claim anchor integrity failure")
			}
			v.claims = append(v.claims, c)
		}
	}
	claimIDs := map[string]bool{}
	for _, c := range v.claims {
		claimIDs[c.ID] = true
	}
	for _, r := range s.reviews {
		if claimIDs[r.ClaimID] && !r.ReviewedAt.After(q.AsOf) {
			v.reviews = append(v.reviews, r)
		}
	}
	slices.SortFunc(v.grants, func(a, b Grant) int { return cmpString(a.ID, b.ID) })
	slices.SortFunc(v.revocations, func(a, b Revocation) int { return cmpString(a.ID, b.ID) })
	slices.SortFunc(v.tasks, func(a, b Task) int { return cmpString(a.ID, b.ID) })
	slices.SortFunc(v.attempts, func(a, b Attempt) int { return cmpString(a.ID, b.ID) })
	slices.SortFunc(v.artifacts, func(a, b artifactEntry) int { return cmpString(a.ID, b.ID) })
	slices.SortFunc(v.claims, func(a, b Claim) int { return cmpString(a.ID, b.ID) })
	slices.SortFunc(v.reviews, func(a, b Review) int { return cmpString(a.ID, b.ID) })
	i := visibleInput{Grants: v.grants, Revocations: v.revocations, Tasks: v.tasks, Attempts: v.attempts, Claims: v.claims, Reviews: v.reviews}
	for _, a := range v.artifacts {
		i.Artifacts = append(i.Artifacts, a.Artifact)
	}
	return v, i, nil
}

func cmpString(a, b string) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func (s snapshot) allowed(scope Scope, at time.Time) bool {
	count := 0
	for _, g := range s.grants {
		if g.Scope != scope || g.ReviewedAt.After(at) || g.ValidFrom.After(at) || !at.Before(g.ExpiresAt) ||
			!g.Rights.Access || !g.Rights.Automation || !g.Rights.Retention || !g.Rights.Redistribution {
			continue
		}
		revoked := false
		for _, r := range s.revocations {
			if r.GrantID == g.ID && !r.ReviewedAt.After(at) && !r.EffectiveAt.After(at) {
				revoked = true
			}
		}
		if !revoked {
			count++
		}
	}
	return count == 1
}

func (s snapshot) routeAllowed(a artifactEntry, at time.Time) bool {
	for _, host := range a.RouteHosts {
		scope := a.Scope
		scope.Host = host
		if !s.allowed(scope, at) {
			return false
		}
	}
	return true
}

func (j *Journal) AsKnown(q Query) (Report, error) {
	if j == nil || !validCode(q.IssuerRef) || q.AsOf.IsZero() || q.EffectiveAt.IsZero() || q.EffectiveAt.After(q.AsOf) {
		return Report{}, errors.New("invalid synthetic projection query")
	}
	s, in, err := j.copy().visible(q)
	if err != nil {
		return Report{}, err
	}
	inputHash, err := hashJSON(in)
	if err != nil {
		return Report{}, err
	}
	r := Report{Version: Version, State: "BLOCKED", Query: q, InputSHA256: inputHash}
	gaps := map[string]bool{}
	addGap := func(code string) { gaps[code] = true }
	if len(s.tasks) == 0 {
		addGap("NO_PLANNED_SEARCH")
	}
	artifacts := map[string]artifactEntry{}
	for _, a := range s.artifacts {
		artifacts[a.ID] = a
	}
	found := map[string]bool{}
	for _, t := range s.tasks {
		var latest *Attempt
		for i := range s.attempts {
			a := &s.attempts[i]
			if a.TaskID != t.ID {
				continue
			}
			if latest == nil || a.At.After(latest.At) {
				latest = a
			} else if a.At.Equal(latest.At) {
				addGap("AMBIGUOUS_SEARCH_OUTCOME")
			}
		}
		if latest == nil {
			r.Search = append(r.Search, SearchStatus{TaskID: t.ID, Outcome: Unsearched})
			addGap("UNSEARCHED")
			continue
		}
		r.Search = append(r.Search, SearchStatus{TaskID: t.ID, Outcome: latest.Outcome})
		if latest.Outcome == Denied {
			addGap("DENIED_SEARCH")
			continue
		}
		if !s.allowed(t.Scope, latest.At) || !s.allowed(t.Scope, q.AsOf) {
			addGap("SEARCH_RIGHTS_UNKNOWN")
			continue
		}
		switch latest.Outcome {
		case Failed:
			addGap("FAILED_SEARCH")
		case NoResult:
			addGap("NO_RESULT_SEARCH")
		case Found:
			a, ok := artifacts[latest.ArtifactID]
			if !ok || a.TaskID != t.ID || a.RetrievedAt.After(latest.At) || !s.routeAllowed(a, a.RetrievedAt) || !s.routeAllowed(a, latest.At) || !s.routeAllowed(a, q.AsOf) {
				addGap("ARTIFACT_OR_RIGHTS_MISSING")
			} else {
				found[a.ID] = true
			}
		}
		for _, attempt := range s.attempts {
			if attempt.TaskID != t.ID || attempt.Outcome != Found {
				continue
			}
			a, ok := artifacts[attempt.ArtifactID]
			if !ok || a.TaskID != t.ID || a.RetrievedAt.After(attempt.At) || !s.allowed(t.Scope, attempt.At) ||
				!s.routeAllowed(a, a.RetrievedAt) || !s.routeAllowed(a, attempt.At) || !s.routeAllowed(a, q.AsOf) {
				addGap("ARTIFACT_OR_RIGHTS_MISSING")
			} else {
				found[a.ID] = true
			}
		}
	}
	reviews := map[string][]Review{}
	for _, v := range s.reviews {
		reviews[v.ClaimID] = append(reviews[v.ClaimID], v)
	}
	claims := map[string]Claim{}
	for _, c := range s.claims {
		claims[c.ID] = c
	}
	for _, a := range s.artifacts {
		if !found[a.ID] {
			addGap("UNLINKED_ARTIFACT")
			continue
		}
		hasClaim := false
		for _, c := range s.claims {
			if c.ArtifactID == a.ID {
				hasClaim = true
				break
			}
		}
		if !hasClaim {
			addGap("FOUND_ARTIFACT_WITHOUT_CLAIM")
		}
	}
	accepted := map[string]Review{}
	for _, c := range s.claims {
		a := artifacts[c.ArtifactID]
		if !found[c.ArtifactID] {
			addGap("CLAIM_SOURCE_UNAVAILABLE")
			continue
		}
		if a.EffectiveFrom.After(q.EffectiveAt) || c.EffectiveFrom.After(q.EffectiveAt) {
			continue
		}
		if len(reviews[c.ID]) != 1 {
			addGap("CLAIM_REVIEW_MISSING_OR_AMBIGUOUS")
			continue
		}
		v := reviews[c.ID][0]
		if v.Decision == Accept {
			accepted[c.ID] = v
		}
	}
	children := map[string][]string{}
	for id, v := range accepted {
		if v.Corrects == "" {
			continue
		}
		prior, ok := accepted[v.Corrects]
		p, pOK := claims[v.Corrects]
		c := claims[id]
		if !ok || !pOK || p.Kind != c.Kind || p.Period != c.Period || !prior.ReviewedAt.Before(v.ReviewedAt) {
			addGap("INVALID_CORRECTION_CHAIN")
			continue
		}
		children[v.Corrects] = append(children[v.Corrects], id)
	}
	groups := map[string][]string{}
	for id := range accepted {
		c := claims[id]
		groups[c.Kind+"\x00"+c.Period] = append(groups[c.Kind+"\x00"+c.Period], id)
	}
	for _, group := range groups {
		roots := []string{}
		for _, id := range group {
			if accepted[id].Corrects == "" {
				roots = append(roots, id)
			}
		}
		if len(roots) != 1 {
			addGap("CONFLICTING_CLAIMS")
			continue
		}
		chain := []string{}
		seen := map[string]bool{}
		cur := roots[0]
		for {
			if seen[cur] {
				addGap("INVALID_CORRECTION_CHAIN")
				break
			}
			seen[cur] = true
			chain = append(chain, cur)
			if len(children[cur]) > 1 {
				addGap("FORKED_CORRECTION_CHAIN")
				break
			}
			if len(children[cur]) == 0 {
				break
			}
			cur = children[cur][0]
		}
		if len(seen) != len(group) {
			addGap("CONFLICTING_CLAIMS")
		}
		if len(seen) == len(group) && len(children[cur]) == 0 {
			c := claims[cur]
			r.Selected = append(r.Selected, SelectedClaim{Claim: c, ArtifactSHA256: artifacts[c.ArtifactID].SHA256, Chain: chain})
		}
	}
	slices.SortFunc(r.Selected, func(a, b SelectedClaim) int { return cmpString(a.Claim.ID, b.Claim.ID) })
	if len(r.Selected) == 0 {
		addGap("NO_SELECTED_VERIFIED_CLAIM")
	}
	for code := range gaps {
		r.Gaps = append(r.Gaps, code)
	}
	slices.Sort(r.Gaps)
	if len(r.Gaps) == 0 {
		r.State = "SYNTHETIC_EVIDENCE_PROJECTED"
	}
	r.Digest, err = hashJSON(r)
	if err != nil {
		return Report{}, err
	}
	return r, nil
}
