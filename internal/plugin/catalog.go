package plugin

import (
	"container/list"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	codexRecentLimit        = 1024
	codexRecentModelLimit   = 64
	codexAPIKeyPrefix       = "codex:apikey:"
	codexAPIKeyMissingPicks = 2
	codexAPIKeyRetryGrace   = 30 * time.Second
	codexRecentRetentionTTL = time.Hour
)

type recentCodexAccount struct {
	account      CodexAuthAccount
	seq          uint64
	lastSeen     time.Time
	missingSince time.Time
	missedPicks  int
	models       map[string]struct{}
}

func (e *recentCodexAccount) addModel(model string) {
	if model == "" {
		return
	}
	if e.models == nil {
		e.models = make(map[string]struct{})
	}
	if _, ok := e.models[model]; ok || len(e.models) >= codexRecentModelLimit {
		return
	}
	e.models[model] = struct{}{}
}

// HostAuthFile is the allowlisted projection of a host.auth.list entry. Never
// retain the host's credential JSON, file paths, or arbitrary metadata here.
type HostAuthFile struct {
	ID          string `json:"id"`
	Provider    string `json:"provider"`
	Name        string `json:"name"`
	Label       string `json:"label"`
	Email       string `json:"email"`
	Status      string `json:"status"`
	Disabled    bool   `json:"disabled"`
	Unavailable bool   `json:"unavailable"`
	Priority    int    `json:"priority"`
}

// AuthFileLister returns the complete host directory, or an error when the
// callback is unsupported or the directory could not be read.
type AuthFileLister func() ([]HostAuthFile, error)

type CodexAuthAccount struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Name        string `json:"name"`
	Email       string `json:"email"`
	Status      string `json:"status"`
	Disabled    bool   `json:"disabled"`
	Unavailable bool   `json:"unavailable"`
	Priority    int    `json:"priority"`
	Source      string `json:"source"`
}

// BindingDiagnostics reports observed scheduler callback activity only.
type BindingDiagnostics struct {
	SchedulerPickCount  uint64 `json:"scheduler_pick_count"`
	LastSchedulerPickAt string `json:"last_scheduler_pick_at,omitempty"`
}

type CodexAuthListResponse struct {
	Available   bool               `json:"available"`
	Source      string             `json:"source"`
	Accounts    []CodexAuthAccount `json:"accounts"`
	Error       string             `json:"error,omitempty"`
	Diagnostics BindingDiagnostics `json:"diagnostics"`
}

type codexCatalog struct {
	mu         sync.Mutex
	lister     AuthFileLister
	recent     map[string]*list.Element
	order      list.List
	observeSeq uint64
	pickCount  uint64
	lastPick   time.Time
	now        func() time.Time
}

func newCodexCatalog() *codexCatalog {
	return &codexCatalog{
		recent: make(map[string]*list.Element),
		now:    func() time.Time { return time.Now().UTC() },
	}
}

func (c *codexCatalog) currentTime() time.Time {
	if c.now != nil {
		return c.now().UTC()
	}
	return time.Now().UTC()
}

// SetAuthFileLister also works in non-cshared builds; only the executable's C
// ABI bridge depends on the host allocator and callback function pointers.
func (a *App) SetAuthFileLister(fn AuthFileLister) {
	a.catalog.mu.Lock()
	a.catalog.lister = fn
	a.catalog.mu.Unlock()
}

func (c *codexCatalog) observe(candidates []SchedulerAuthCandidate) {
	c.observePick(SchedulerPickRequest{Candidates: candidates})
}

func (c *codexCatalog) observePick(req SchedulerPickRequest) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.currentTime()
	c.pickCount++
	c.lastPick = now
	c.observeSeq++

	model := strings.ToLower(strings.TrimSpace(req.Model))
	codexPick := bindingRequestIncludesCodex(req)
	var present map[string]bool
	if model != "" {
		present = make(map[string]bool, len(req.Candidates))
	}

	for _, candidate := range req.Candidates {
		if !isCodexProvider(candidate.Provider) || strings.TrimSpace(candidate.ID) == "" {
			continue
		}
		codexPick = true
		if present != nil {
			present[candidate.ID] = true
		}
		// Copy only display fields, never the attributes or metadata maps. In
		// particular, metadata can contain live credentials.
		account := CodexAuthAccount{
			ID:          candidate.ID,
			Name:        candidate.Attributes["name"],
			Label:       candidate.Attributes["label"],
			Email:       candidate.Attributes["email"],
			Status:      candidate.Status,
			Disabled:    strings.EqualFold(candidate.Status, "disabled"),
			Unavailable: strings.EqualFold(candidate.Status, "unavailable"),
			Priority:    candidate.Priority,
			Source:      "recent",
		}
		if element := c.recent[account.ID]; element != nil {
			entry := element.Value.(recentCodexAccount)
			entry.account = account
			entry.seq = c.observeSeq
			entry.lastSeen = now
			entry.missingSince = time.Time{}
			entry.missedPicks = 0
			entry.addModel(model)
			element.Value = entry
			c.order.MoveToBack(element)
			continue
		}
		if len(c.recent) == codexRecentLimit {
			oldest := c.order.Front()
			delete(c.recent, oldest.Value.(recentCodexAccount).account.ID)
			c.order.Remove(oldest)
		}
		entry := recentCodexAccount{
			account:  account,
			seq:      c.observeSeq,
			lastSeen: now,
		}
		entry.addModel(model)
		c.recent[account.ID] = c.order.PushBack(entry)
	}

	// Host retries omit the just-tried candidate from req.Candidates on the
	// next attempt. Require sustained absence (multiple misses past the retry
	// grace window) before pruning an observation on the same model.
	if codexPick && model != "" {
		for id, element := range c.recent {
			if present[id] {
				continue
			}
			entry := element.Value.(recentCodexAccount)
			if _, seenForModel := entry.models[model]; !seenForModel {
				continue
			}
			if entry.missingSince.IsZero() {
				entry.missingSince = now
			}
			entry.missedPicks++
			if entry.missedPicks >= codexAPIKeyMissingPicks && now.Sub(entry.lastSeen) >= codexAPIKeyRetryGrace {
				delete(c.recent, id)
				c.order.Remove(element)
				continue
			}
			element.Value = entry
		}
	}
	c.pruneExpiredLocked(now)
}

func (c *codexCatalog) pruneExpiredLocked(now time.Time) {
	for id, element := range c.recent {
		entry := element.Value.(recentCodexAccount)
		if !entry.lastSeen.IsZero() && now.Sub(entry.lastSeen) > codexRecentRetentionTTL {
			delete(c.recent, id)
			c.order.Remove(element)
		}
	}
}

func (c *codexCatalog) pruneMissingHostEntries(hostIDs map[string]bool, maxSeq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, element := range c.recent {
		if hostIDs[id] || isCodexAPIKeyID(id) {
			continue
		}
		entry := element.Value.(recentCodexAccount)
		if entry.seq <= maxSeq {
			delete(c.recent, id)
			c.order.Remove(element)
		}
	}
}

func (c *codexCatalog) list() CodexAuthListResponse {
	c.mu.Lock()
	now := c.currentTime()
	c.pruneExpiredLocked(now)
	lister := c.lister
	snapshotSeq := c.observeSeq
	diagnostics := BindingDiagnostics{
		SchedulerPickCount: c.pickCount,
	}
	if !c.lastPick.IsZero() {
		diagnostics.LastSchedulerPickAt = c.lastPick.Format(time.RFC3339Nano)
	}
	recentSnapshot := make(map[string]CodexAuthAccount, len(c.recent))
	for id, element := range c.recent {
		recentSnapshot[id] = element.Value.(recentCodexAccount).account
	}
	c.mu.Unlock()

	response := CodexAuthListResponse{
		Source:      "unavailable",
		Accounts:    make([]CodexAuthAccount, 0, len(recentSnapshot)),
		Diagnostics: diagnostics,
	}
	if lister == nil {
		response.Error = "host.auth.list is unavailable"
		for _, account := range recentSnapshot {
			response.Accounts = append(response.Accounts, account)
		}
	} else if files, err := lister(); err != nil {
		// Host errors may include paths or raw credential data. Expose the
		// failure, not the untrusted error payload.
		response.Error = "host.auth.list failed"
		for _, account := range recentSnapshot {
			response.Accounts = append(response.Accounts, account)
		}
	} else {
		response.Available = true
		response.Source = "host"
		hostIDs := make(map[string]bool, len(files))
		accounts := make(map[string]CodexAuthAccount, len(files))
		for _, file := range files {
			if !isCodexProvider(file.Provider) || strings.TrimSpace(file.ID) == "" || hostIDs[file.ID] {
				continue
			}
			hostIDs[file.ID] = true
			account := CodexAuthAccount{
				ID:          file.ID,
				Name:        file.Name,
				Label:       file.Label,
				Email:       file.Email,
				Status:      file.Status,
				Disabled:    file.Disabled || strings.EqualFold(file.Status, "disabled"),
				Unavailable: file.Unavailable || strings.EqualFold(file.Status, "unavailable"),
				Priority:    file.Priority,
				Source:      "host",
			}
			if recent, ok := recentSnapshot[file.ID]; ok {
				account.Source = "host+recent"
				if account.Name == "" {
					account.Name = recent.Name
				}
				if account.Label == "" {
					account.Label = recent.Label
				}
				if account.Email == "" {
					account.Email = recent.Email
				}
			}
			accounts[file.ID] = account
		}
		// Keep active external Codex API key observations (codex:apikey:*),
		// which come from config.yaml rather than host.auth.list auth files.
		// File-backed OAuth accounts absent from a successful host directory
		// have been removed and are pruned rather than returned as ghosts.
		for id, account := range recentSnapshot {
			if hostIDs[id] {
				continue
			}
			if isCodexAPIKeyID(id) {
				accounts[id] = account
			}
		}
		c.pruneMissingHostEntries(hostIDs, snapshotSeq)
		for _, account := range accounts {
			response.Accounts = append(response.Accounts, account)
		}
	}
	if !response.Available && len(response.Accounts) > 0 {
		response.Source = "recent"
	}
	sort.Slice(response.Accounts, func(i, j int) bool {
		return response.Accounts[i].ID < response.Accounts[j].ID
	})
	return response
}

func isCodexProvider(provider string) bool {
	return strings.EqualFold(strings.TrimSpace(provider), "codex")
}

func isCodexAPIKeyID(id string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(id)), codexAPIKeyPrefix)
}
