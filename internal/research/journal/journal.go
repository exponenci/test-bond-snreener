// Package journal exercises synthetic research rights and correction history in memory.
// It does not authorize live collection or owner decisions.
package journal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sigaziev/bond-screener/internal/research/acquire"
)

const Version = "m4b-synthetic-evidence-journal-v1"

const (
	maxItems         = 64
	maxArtifactBytes = 1 << 20
	maxTotalBytes    = 8 << 20
	maxPolicyBytes   = 64 << 10
)

var codePattern = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,128}$`)
var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var hostPattern = regexp.MustCompile(`^[a-z0-9.-]{3,128}$`)

type Scope struct {
	Source    string         `json:"source"`
	Host      string         `json:"host"`
	Method    acquire.Method `json:"method"`
	IssuerRef string         `json:"issuer_ref"`
	Period    string         `json:"period"`
	Purpose   string         `json:"purpose"`
}

type Rights struct {
	Access         bool `json:"access"`
	Automation     bool `json:"automation"`
	Retention      bool `json:"retention"`
	Redistribution bool `json:"redistribution"`
}

type PolicyEvidence struct {
	Ref         string    `json:"ref"`
	SHA256      string    `json:"sha256"`
	PublishedAt time.Time `json:"published_at"`
	RetrievedAt time.Time `json:"retrieved_at"`
	Bytes       []byte    `json:"-"`
}

type Grant struct {
	ID         string         `json:"id"`
	Scope      Scope          `json:"scope"`
	Rights     Rights         `json:"rights"`
	Terms      PolicyEvidence `json:"terms"`
	Robots     PolicyEvidence `json:"robots"`
	ReviewedAt time.Time      `json:"reviewed_at"`
	ValidFrom  time.Time      `json:"valid_from"`
	ExpiresAt  time.Time      `json:"expires_at"`
	Synthetic  bool           `json:"synthetic"`
}

type Revocation struct {
	ID          string    `json:"id"`
	GrantID     string    `json:"grant_id"`
	ReviewedAt  time.Time `json:"reviewed_at"`
	EffectiveAt time.Time `json:"effective_at"`
	ReasonCode  string    `json:"reason_code"`
	Synthetic   bool      `json:"synthetic"`
}

type Task struct {
	ID        string    `json:"id"`
	Scope     Scope     `json:"scope"`
	PlannedAt time.Time `json:"planned_at"`
	Synthetic bool      `json:"synthetic"`
}

const (
	Denied     = "DENIED"
	Failed     = "FAILED"
	NoResult   = "NO_RESULT"
	Found      = "FOUND"
	Unsearched = "UNSEARCHED"
)

type Attempt struct {
	ID         string    `json:"id"`
	TaskID     string    `json:"task_id"`
	Outcome    string    `json:"outcome"`
	At         time.Time `json:"at"`
	ArtifactID string    `json:"artifact_id,omitempty"`
	ReasonCode string    `json:"reason_code,omitempty"`
	Synthetic  bool      `json:"synthetic"`
}

type Artifact struct {
	ID            string    `json:"id"`
	TaskID        string    `json:"task_id"`
	Scope         Scope     `json:"scope"`
	RouteHosts    []string  `json:"route_hosts"`
	SHA256        string    `json:"sha256"`
	PublishedAt   time.Time `json:"published_at"`
	EffectiveFrom time.Time `json:"effective_from"`
	RetrievedAt   time.Time `json:"retrieved_at"`
	Synthetic     bool      `json:"synthetic"`
}

type Claim struct {
	ID            string    `json:"id"`
	ArtifactID    string    `json:"artifact_id"`
	Kind          string    `json:"kind"`
	Period        string    `json:"period"`
	Value         string    `json:"value"`
	Unit          string    `json:"unit"`
	Location      string    `json:"location"`
	ByteStart     int       `json:"byte_start"`
	ByteEnd       int       `json:"byte_end"`
	PublishedAt   time.Time `json:"published_at"`
	EffectiveFrom time.Time `json:"effective_from"`
	RetrievedAt   time.Time `json:"retrieved_at"`
	Synthetic     bool      `json:"synthetic"`
}

const (
	Accept = "ACCEPT"
	Reject = "REJECT"
)

type Review struct {
	ID         string    `json:"id"`
	ClaimID    string    `json:"claim_id"`
	Corrects   string    `json:"corrects,omitempty"`
	Decision   string    `json:"decision"`
	ReviewedAt time.Time `json:"reviewed_at"`
	ReasonCode string    `json:"reason_code"`
	Synthetic  bool      `json:"synthetic"`
}

type artifactEntry struct {
	Artifact
	raw []byte
}

type Journal struct {
	mu          sync.RWMutex
	grants      []Grant
	revocations []Revocation
	tasks       []Task
	attempts    []Attempt
	artifacts   []artifactEntry
	claims      []Claim
	reviews     []Review
	bytes       int
	policyBytes int
}

func New() *Journal { return &Journal{} }

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validCode(s string) bool { return codePattern.MatchString(s) }

func validScope(s Scope) bool {
	return validCode(s.Source) && validCode(s.IssuerRef) && validCode(s.Period) && validCode(s.Purpose) &&
		hostPattern.MatchString(s.Host) && s.Host[0] != '.' && s.Host[len(s.Host)-1] != '.' &&
		!strings.Contains(s.Host, "..") && strings.Contains(s.Host, ".") &&
		!slices.Contains([]string{"localhost", "local"}, s.Host) &&
		(s.Method == acquire.APIFeed || s.Method == acquire.DirectDocument || s.Method == acquire.WebDiscovery)
}

func validEvidence(e PolicyEvidence, reviewed time.Time) bool {
	return validCode(e.Ref) && digestPattern.MatchString(e.SHA256) && !e.PublishedAt.IsZero() &&
		!e.RetrievedAt.Before(e.PublishedAt) && !e.RetrievedAt.After(reviewed) &&
		len(e.Bytes) > 0 && len(e.Bytes) <= maxPolicyBytes && digest(e.Bytes) == e.SHA256
}

func appendUnique[T any](items *[]T, id string, key func(T) string, item T) error {
	if len(*items) >= maxItems {
		return errors.New("synthetic journal item limit")
	}
	for _, existing := range *items {
		if key(existing) == id {
			return errors.New("duplicate synthetic journal ID")
		}
	}
	*items = append(*items, item)
	return nil
}

func (j *Journal) AddGrant(g Grant) error {
	if j == nil || !g.Synthetic || !validCode(g.ID) || !validScope(g.Scope) || g.ReviewedAt.IsZero() ||
		g.ValidFrom.IsZero() || !g.ExpiresAt.After(g.ValidFrom) || !validEvidence(g.Terms, g.ReviewedAt) || !validEvidence(g.Robots, g.ReviewedAt) {
		return errors.New("invalid synthetic grant")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	needed := len(g.Terms.Bytes) + len(g.Robots.Bytes)
	if j.policyBytes+needed > maxTotalBytes {
		return errors.New("synthetic policy byte budget exceeded")
	}
	g.Terms.Bytes = slices.Clone(g.Terms.Bytes)
	g.Robots.Bytes = slices.Clone(g.Robots.Bytes)
	if err := appendUnique(&j.grants, g.ID, func(x Grant) string { return x.ID }, g); err != nil {
		return err
	}
	j.policyBytes += needed
	return nil
}

func (j *Journal) Revoke(r Revocation) error {
	if j == nil || !r.Synthetic || !validCode(r.ID) || !validCode(r.GrantID) || !validCode(r.ReasonCode) || r.ReviewedAt.IsZero() || r.EffectiveAt.IsZero() {
		return errors.New("invalid synthetic revocation")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	found := false
	for _, g := range j.grants {
		if g.ID == r.GrantID && !r.ReviewedAt.Before(g.ReviewedAt) {
			found = true
		}
	}
	if !found {
		return errors.New("revocation target unavailable")
	}
	return appendUnique(&j.revocations, r.ID, func(x Revocation) string { return x.ID }, r)
}

func (j *Journal) AddTask(t Task) error {
	if j == nil || !t.Synthetic || !validCode(t.ID) || !validScope(t.Scope) || t.PlannedAt.IsZero() {
		return errors.New("invalid synthetic task")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return appendUnique(&j.tasks, t.ID, func(x Task) string { return x.ID }, t)
}

func (j *Journal) AddAttempt(a Attempt) error {
	if j == nil || !a.Synthetic || !validCode(a.ID) || !validCode(a.TaskID) || a.At.IsZero() ||
		(a.Outcome != Denied && a.Outcome != Failed && a.Outcome != NoResult && a.Outcome != Found) ||
		(a.Outcome == Found && (!validCode(a.ArtifactID) || a.ReasonCode != "")) ||
		(a.Outcome != Found && (a.ArtifactID != "" || !validCode(a.ReasonCode))) {
		return errors.New("invalid synthetic search outcome")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	found := false
	for _, t := range j.tasks {
		found = found || t.ID == a.TaskID && !a.At.Before(t.PlannedAt)
	}
	if !found {
		return errors.New("search task absent")
	}
	return appendUnique(&j.attempts, a.ID, func(x Attempt) string { return x.ID }, a)
}

func (j *Journal) AddArtifact(a Artifact, raw []byte) error {
	if j == nil || !a.Synthetic || !validCode(a.ID) || !validCode(a.TaskID) || !validScope(a.Scope) ||
		len(a.RouteHosts) == 0 || len(a.RouteHosts) > 4 || a.RouteHosts[0] != a.Scope.Host ||
		!digestPattern.MatchString(a.SHA256) || len(raw) == 0 || len(raw) > maxArtifactBytes || digest(raw) != a.SHA256 ||
		a.PublishedAt.IsZero() || a.EffectiveFrom.IsZero() || a.RetrievedAt.Before(a.PublishedAt) {
		return errors.New("invalid synthetic artifact")
	}
	for _, host := range a.RouteHosts {
		s := a.Scope
		s.Host = host
		if !validScope(s) {
			return errors.New("invalid synthetic redirect host")
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	found := false
	for _, t := range j.tasks {
		found = found || t.ID == a.TaskID && t.Scope == a.Scope && !a.RetrievedAt.Before(t.PlannedAt)
	}
	if !found || j.bytes+len(raw) > maxTotalBytes {
		return errors.New("artifact task mismatch or byte budget exceeded")
	}
	a.RouteHosts = slices.Clone(a.RouteHosts)
	entry := artifactEntry{Artifact: a, raw: slices.Clone(raw)}
	if err := appendUnique(&j.artifacts, a.ID, func(x artifactEntry) string { return x.ID }, entry); err != nil {
		return err
	}
	j.bytes += len(raw)
	return nil
}

func (j *Journal) AddClaim(c Claim) error {
	if j == nil || !c.Synthetic || !validCode(c.ID) || !validCode(c.ArtifactID) || !validCode(c.Kind) ||
		!validCode(c.Period) || !validCode(c.Value) || !validCode(c.Unit) || !validCode(c.Location) ||
		c.PublishedAt.IsZero() || c.EffectiveFrom.IsZero() || c.RetrievedAt.Before(c.PublishedAt) {
		return errors.New("invalid synthetic claim")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	found := false
	for _, a := range j.artifacts {
		found = found || a.ID == c.ArtifactID && a.Scope.Period == c.Period && !c.PublishedAt.Before(a.PublishedAt) && !c.RetrievedAt.Before(a.RetrievedAt) &&
			c.ByteStart >= 0 && c.ByteEnd > c.ByteStart && c.ByteEnd <= len(a.raw) &&
			bytes.Equal(a.raw[c.ByteStart:c.ByteEnd], []byte(c.Value)) &&
			c.Location == fmt.Sprintf("byte:%d-%d", c.ByteStart, c.ByteEnd)
	}
	if !found {
		return errors.New("claim lacks matching artifact")
	}
	return appendUnique(&j.claims, c.ID, func(x Claim) string { return x.ID }, c)
}

func (j *Journal) AddReview(r Review) error {
	if j == nil || !r.Synthetic || !validCode(r.ID) || !validCode(r.ClaimID) || !validCode(r.ReasonCode) ||
		(r.Decision != Accept && r.Decision != Reject) || (r.Decision == Reject && r.Corrects != "") ||
		(r.Corrects != "" && !validCode(r.Corrects)) || r.ReviewedAt.IsZero() {
		return errors.New("invalid synthetic claim review")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	found := false
	for _, c := range j.claims {
		found = found || c.ID == r.ClaimID && !c.RetrievedAt.After(r.ReviewedAt)
	}
	if !found {
		return errors.New("reviewed claim unavailable")
	}
	return appendUnique(&j.reviews, r.ID, func(x Review) string { return x.ID }, r)
}

type snapshot struct {
	grants      []Grant
	revocations []Revocation
	tasks       []Task
	attempts    []Attempt
	artifacts   []artifactEntry
	claims      []Claim
	reviews     []Review
}

func (j *Journal) copy() snapshot {
	j.mu.RLock()
	defer j.mu.RUnlock()
	s := snapshot{grants: slices.Clone(j.grants), revocations: slices.Clone(j.revocations), tasks: slices.Clone(j.tasks), attempts: slices.Clone(j.attempts), artifacts: slices.Clone(j.artifacts), claims: slices.Clone(j.claims), reviews: slices.Clone(j.reviews)}
	for i := range s.grants {
		s.grants[i].Terms.Bytes = slices.Clone(s.grants[i].Terms.Bytes)
		s.grants[i].Robots.Bytes = slices.Clone(s.grants[i].Robots.Bytes)
	}
	for i := range s.artifacts {
		s.artifacts[i].raw = slices.Clone(s.artifacts[i].raw)
		s.artifacts[i].RouteHosts = slices.Clone(s.artifacts[i].RouteHosts)
	}
	return s
}

func (*Journal) String() string         { return "ResearchJournal{synthetic_evidence:REDACTED}" }
func (j *Journal) GoString() string     { return j.String() }
func (j *Journal) LogValue() slog.Value { return slog.StringValue(j.String()) }
