// Package acquire defines the bounded, read-only issuer evidence boundary.
package acquire

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

type Method string

const (
	APIFeed        Method = "API_FEED"
	DirectDocument Method = "DIRECT_DOCUMENT"
	WebDiscovery   Method = "WEB_DISCOVERY"
)

type Task struct {
	IssuerRef     string
	Period        string
	Kind          string
	Method        Method
	AsOf          time.Time
	URL           string
	Source        string
	PublishedAt   time.Time
	EffectiveFrom time.Time
}

type Result struct {
	Artifacts []Artifact
	Failures  []RetrievalFailure
	// Payloads are ephemeral bytes keyed by artifact ID; callers must arrange
	// permitted encrypted retention before using live content as evidence.
	Payloads map[string][]byte
}

// Adapter returns evidence or explicit gaps; a discovery hint is not evidence.
type Adapter interface {
	Acquire(context.Context, Task) (Result, error)
}

type Artifact struct {
	ID            string
	IssuerRef     string
	Source        string
	URL           string
	RedirectChain []string
	Method        Method
	MediaType     string
	SHA256        string
	StorageRef    string
	PublishedAt   time.Time
	EffectiveFrom time.Time
	EffectiveTo   *time.Time
	RetrievedAt   time.Time
	Status        string
	Synthetic     bool
}

type Claim struct {
	ID            string
	ArtifactID    string
	IssuerRef     string
	Kind          string
	Period        string
	Value         string
	Unit          string
	Location      string
	Method        string
	Status        string
	PublishedAt   time.Time
	EffectiveFrom time.Time
	EffectiveTo   *time.Time
	RetrievedAt   time.Time
	Synthetic     bool
}

type RetrievalFailure struct {
	ID          string
	IssuerRef   string
	Source      string
	URL         string
	Method      Method
	Code        string
	Detail      string
	AttemptedAt time.Time
	Synthetic   bool
}

type MappingReview struct {
	ID            string
	IssuerRef     string
	TargetRef     string
	Relation      string
	Decision      string
	EvidenceIDs   []string
	ReviewedAt    time.Time
	EffectiveFrom time.Time
	EffectiveTo   *time.Time
	Synthetic     bool
}

const (
	ReviewApprove = "APPROVE"
	ReviewReject  = "REJECT"
)

type Query struct {
	IssuerRef   string
	DecisionAt  time.Time
	EffectiveAt time.Time
}

type Snapshot struct {
	Artifacts []Artifact
	Claims    []Claim
	Failures  []RetrievalFailure
	Reviews   []MappingReview
}

// Store is an append-only fixture implementation of the durable evidence contract.
type Store struct {
	mu        sync.RWMutex
	artifacts map[string]Artifact
	bytes     map[string][]byte
	claims    map[string]Claim
	failures  map[string]RetrievalFailure
	reviews   map[string]MappingReview
}

func NewStore() *Store {
	return &Store{artifacts: map[string]Artifact{}, bytes: map[string][]byte{}, claims: map[string]Claim{}, failures: map[string]RetrievalFailure{}, reviews: map[string]MappingReview{}}
}

func (s *Store) AddArtifact(a Artifact) error {
	if err := validateArtifact(a); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.artifacts[a.ID]; exists {
		return fmt.Errorf("artifact %q already exists", a.ID)
	}
	a.RedirectChain = append([]string(nil), a.RedirectChain...)
	a.EffectiveTo = copyTime(a.EffectiveTo)
	s.artifacts[a.ID] = a
	return nil
}

// AddArtifactBytes retains only synthetic fixture bytes in this unencrypted store.
func (s *Store) AddArtifactBytes(a Artifact, raw []byte) error {
	if !a.Synthetic || len(raw) == 0 || len(raw) > 10<<20 || ContentSHA256(raw) != a.SHA256 {
		return errors.New("fixture bytes absent, oversized, or checksum mismatch")
	}
	if err := validateArtifact(a); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.artifacts[a.ID]; exists {
		return fmt.Errorf("artifact %q already exists", a.ID)
	}
	a.RedirectChain = append([]string(nil), a.RedirectChain...)
	a.EffectiveTo = copyTime(a.EffectiveTo)
	s.artifacts[a.ID] = a
	s.bytes[a.ID] = append([]byte(nil), raw...)
	return nil
}

func (s *Store) Bytes(id string) ([]byte, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, ok := s.bytes[id]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), raw...), true
}

func (s *Store) AddClaim(c Claim) error {
	if err := validateClaim(c); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.claims[c.ID]; exists {
		return fmt.Errorf("claim %q already exists", c.ID)
	}
	a, exists := s.artifacts[c.ArtifactID]
	if !exists || a.IssuerRef != c.IssuerRef || a.RetrievedAt.After(c.RetrievedAt) || a.PublishedAt.After(c.PublishedAt) || a.Synthetic != c.Synthetic {
		return errors.New("claim lacks compatible artifact evidence")
	}
	c.EffectiveTo = copyTime(c.EffectiveTo)
	s.claims[c.ID] = c
	return nil
}

func (s *Store) AddFailure(f RetrievalFailure) error {
	if f.ID == "" || f.IssuerRef == "" || f.Code == "" || f.AttemptedAt.IsZero() || !validMethod(f.Method) {
		return errors.New("incomplete retrieval failure")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.failures[f.ID]; exists {
		return fmt.Errorf("failure %q already exists", f.ID)
	}
	s.failures[f.ID] = f
	return nil
}

func (s *Store) AddReview(r MappingReview) error {
	if r.ID == "" || r.IssuerRef == "" || r.TargetRef == "" || (r.Relation != "GROUP" && r.Relation != "GUARANTOR" && r.Relation != "ISSUE") || (r.Decision != ReviewApprove && r.Decision != ReviewReject) || r.ReviewedAt.IsZero() || r.EffectiveFrom.IsZero() || !validRange(r.EffectiveFrom, r.EffectiveTo) {
		return errors.New("incomplete mapping review")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.reviews[r.ID]; exists {
		return fmt.Errorf("review %q already exists", r.ID)
	}
	r.EvidenceIDs = append([]string(nil), r.EvidenceIDs...)
	r.EffectiveTo = copyTime(r.EffectiveTo)
	for _, id := range r.EvidenceIDs {
		if a, ok := s.artifacts[id]; !ok || a.IssuerRef != r.IssuerRef || a.RetrievedAt.After(r.ReviewedAt) || a.Synthetic != r.Synthetic {
			return errors.New("review lacks available artifact evidence")
		}
	}
	s.reviews[r.ID] = r
	return nil
}

func (s *Store) AsKnown(q Query) (Snapshot, error) {
	if q.IssuerRef == "" || q.DecisionAt.IsZero() || q.EffectiveAt.IsZero() {
		return Snapshot{}, errors.New("issuer and both query times required")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out Snapshot
	for _, a := range s.artifacts {
		if a.IssuerRef == q.IssuerRef && !a.PublishedAt.After(q.DecisionAt) && !a.RetrievedAt.After(q.DecisionAt) && active(a.EffectiveFrom, a.EffectiveTo, q.EffectiveAt) {
			a.RedirectChain = append([]string(nil), a.RedirectChain...)
			a.EffectiveTo = copyTime(a.EffectiveTo)
			out.Artifacts = append(out.Artifacts, a)
		}
	}
	for _, c := range s.claims {
		if c.IssuerRef == q.IssuerRef && !c.PublishedAt.After(q.DecisionAt) && !c.RetrievedAt.After(q.DecisionAt) && active(c.EffectiveFrom, c.EffectiveTo, q.EffectiveAt) {
			a := s.artifacts[c.ArtifactID]
			if !a.PublishedAt.After(q.DecisionAt) && !a.RetrievedAt.After(q.DecisionAt) && active(a.EffectiveFrom, a.EffectiveTo, q.EffectiveAt) {
				c.EffectiveTo = copyTime(c.EffectiveTo)
				out.Claims = append(out.Claims, c)
			}
		}
	}
	for _, f := range s.failures {
		if f.IssuerRef == q.IssuerRef && !f.AttemptedAt.After(q.DecisionAt) {
			out.Failures = append(out.Failures, f)
		}
	}
	for _, r := range s.reviews {
		if r.IssuerRef == q.IssuerRef && !r.ReviewedAt.After(q.DecisionAt) && active(r.EffectiveFrom, r.EffectiveTo, q.EffectiveAt) {
			r.EvidenceIDs = append([]string(nil), r.EvidenceIDs...)
			r.EffectiveTo = copyTime(r.EffectiveTo)
			out.Reviews = append(out.Reviews, r)
		}
	}
	sort.Slice(out.Artifacts, func(i, j int) bool { return out.Artifacts[i].ID < out.Artifacts[j].ID })
	sort.Slice(out.Claims, func(i, j int) bool { return out.Claims[i].ID < out.Claims[j].ID })
	sort.Slice(out.Failures, func(i, j int) bool { return out.Failures[i].ID < out.Failures[j].ID })
	sort.Slice(out.Reviews, func(i, j int) bool { return out.Reviews[i].ID < out.Reviews[j].ID })
	return out, nil
}

func validateArtifact(a Artifact) error {
	if a.ID == "" || a.IssuerRef == "" || a.Source == "" || a.URL == "" || a.MediaType == "" || a.StorageRef == "" || a.Status == "" || !validMethod(a.Method) || a.PublishedAt.IsZero() || a.EffectiveFrom.IsZero() || a.RetrievedAt.IsZero() || !validRange(a.EffectiveFrom, a.EffectiveTo) || a.PublishedAt.After(a.RetrievedAt) {
		return errors.New("incomplete or inconsistent artifact")
	}
	if !a.Synthetic {
		return errors.New("live artifact storage disabled until permitted collector and encrypted retention are implemented")
	}
	if len(a.SHA256) != 64 {
		return errors.New("artifact checksum must be SHA-256")
	}
	if _, err := hex.DecodeString(a.SHA256); err != nil || strings.ToLower(a.SHA256) != a.SHA256 {
		return errors.New("artifact checksum must be lowercase SHA-256")
	}
	if len(a.RedirectChain) == 0 || a.RedirectChain[len(a.RedirectChain)-1] != a.URL {
		return errors.New("artifact redirect chain must end at source URL")
	}
	for _, locator := range a.RedirectChain {
		if !safeArtifactLocator(locator, a.Synthetic) {
			return errors.New("unsafe artifact URL or redirect")
		}
	}
	return nil
}

func safeArtifactLocator(raw string, synthetic bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.Host == "" || hasSensitiveQuery(u.Query()) {
		return false
	}
	if synthetic && u.Scheme == "fixture" {
		return true
	}
	if u.Scheme != "https" || u.Port() != "" && u.Port() != "443" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return host != "" && isASCIIHostname(host) && strings.Contains(host, ".") && !strings.Contains(host, "..") && net.ParseIP(host) == nil
}

func validateClaim(c Claim) error {
	if c.ID == "" || c.ArtifactID == "" || c.IssuerRef == "" || c.Kind == "" || c.Location == "" || c.Method == "" || c.Status == "" || c.PublishedAt.IsZero() || c.EffectiveFrom.IsZero() || c.RetrievedAt.IsZero() || !validRange(c.EffectiveFrom, c.EffectiveTo) || c.PublishedAt.After(c.RetrievedAt) {
		return errors.New("incomplete or inconsistent claim")
	}
	return nil
}

func validMethod(m Method) bool                     { return m == APIFeed || m == DirectDocument || m == WebDiscovery }
func validRange(from time.Time, to *time.Time) bool { return to == nil || to.After(from) }
func copyTime(at *time.Time) *time.Time {
	if at == nil {
		return nil
	}
	copy := *at
	return &copy
}
func active(from time.Time, to *time.Time, at time.Time) bool {
	return !from.After(at) && (to == nil || at.Before(*to))
}

// ContentSHA256 keeps the byte identity independent of document filenames and URLs.
func ContentSHA256(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
