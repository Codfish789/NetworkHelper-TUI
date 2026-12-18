package client

import (
	"strings"
	"sync"
	"time"
)

// Provider dynamically tracks NetworkHelper-Core endpoint changes (such as Core restarts
// or rotated Bearer secrets) while reusing idle transports between refreshes.
type Provider struct {
	mu             sync.Mutex
	baseCfg        Config
	pinned         bool
	cur            *Client
	lastDesc       EndpointDescriptor
	lastSystemOnly bool
	lastChecked    time.Time
	minCheckStep   time.Duration
	checking       bool
	closed         bool
}

// NewProvider creates a dynamic Client provider rooted at baseCfg.
func NewProvider(baseCfg Config) *Provider {
	pinned := baseCfg.HTTPURL != "" || baseCfg.IPCPath != ""
	p := &Provider{
		baseCfg:      baseCfg,
		pinned:       pinned,
		minCheckStep: 1500 * time.Millisecond,
	}
	if !pinned {
		if desc, sysOnly, ok := discoverWithMeta(baseCfg.DataDir); ok {
			p.lastDesc = desc
			p.lastSystemOnly = sysOnly
			p.cur = newFromBaseAndDesc(baseCfg, desc, sysOnly)
			p.lastChecked = time.Now()
			return p
		}
	}
	p.cur = New(baseCfg)
	p.lastChecked = time.Now()
	return p
}

func newFromBaseAndDesc(base Config, desc EndpointDescriptor, systemOnly bool) *Client {
	explicitSecret := strings.TrimSpace(base.Secret) != ""
	cfg := base
	cfg.HTTPURL = desc.HTTPURL
	cfg.IPCPath = desc.IPCPath
	if cfg.Secret == "" {
		cfg.Secret = desc.Secret
	}
	return newWithDescriptorPolicy(cfg, desc, true, systemOnly, explicitSecret)
}

// Current returns the active Client, seamlessly refreshing outside the mutex if Core rotated
// its endpoint or secret. Concurrent callers never block on slow network/IPC probes.
func (p *Provider) Current() *Client {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	if p.pinned {
		cur := p.cur
		p.mu.Unlock()
		return cur
	}
	now := time.Now()
	if p.checking || (now.Sub(p.lastChecked) < p.minCheckStep && p.cur != nil) {
		cur := p.cur
		p.mu.Unlock()
		return cur
	}
	p.checking = true
	p.lastChecked = now
	baseCfg := p.baseCfg
	prevDesc := p.lastDesc
	prevSystemOnly := p.lastSystemOnly
	cur := p.cur
	p.mu.Unlock()

	var next *Client
	desc, sysOnly, ok := discoverWithMeta(baseCfg.DataDir)
	if ok && (desc.HTTPURL != prevDesc.HTTPURL ||
		desc.IPCPath != prevDesc.IPCPath ||
		desc.Secret != prevDesc.Secret ||
		desc.SecretConfigured != prevDesc.SecretConfigured ||
		desc.SecretSource != prevDesc.SecretSource ||
		desc.SecretFile != prevDesc.SecretFile ||
		desc.InstanceID != prevDesc.InstanceID ||
		sysOnly != prevSystemOnly) {
		next = newFromBaseAndDesc(baseCfg, desc, sysOnly)
	}

	var old *Client
	p.mu.Lock()
	p.checking = false
	if p.closed {
		p.mu.Unlock()
		if next != nil {
			next.Close()
		}
		return nil
	}
	if next != nil {
		if p.baseCfg.Language != "" {
			next.SetLanguage(p.baseCfg.Language)
		}
		old = p.cur
		p.lastDesc = desc
		p.lastSystemOnly = sysOnly
		p.cur = next
		cur = next
	} else {
		cur = p.cur
	}
	p.mu.Unlock()

	if old != nil {
		old.Close()
	}
	return cur
}

// Refresh forces an immediate endpoint re-discovery outside the mutex and updates the active Client.
func (p *Provider) Refresh() *Client {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	if p.pinned {
		cur := p.cur
		p.mu.Unlock()
		return cur
	}
	baseCfg := p.baseCfg
	p.mu.Unlock()

	desc, sysOnly, ok := discoverWithMeta(baseCfg.DataDir)
	var next *Client
	if ok {
		next = newFromBaseAndDesc(baseCfg, desc, sysOnly)
	} else {
		desc = EndpointDescriptor{}
		sysOnly = false
		next = New(baseCfg)
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		next.Close()
		return nil
	}
	if p.baseCfg.Language != "" {
		next.SetLanguage(p.baseCfg.Language)
	}
	old := p.cur
	p.lastDesc = desc
	p.lastSystemOnly = sysOnly
	p.cur = next
	p.lastChecked = time.Now()
	p.mu.Unlock()

	if old != nil {
		old.Close()
	}
	return next
}

// SetLanguage updates the language sent by both current and future refreshed Clients.
func (p *Provider) SetLanguage(lang string) {
	p.mu.Lock()
	p.baseCfg.Language = lang
	if p.cur != nil {
		p.cur.SetLanguage(lang)
	}
	p.mu.Unlock()
}

// Close releases the currently held Client transports and marks the provider closed.
func (p *Provider) Close() {
	p.mu.Lock()
	p.closed = true
	old := p.cur
	p.cur = nil
	p.mu.Unlock()
	if old != nil {
		old.Close()
	}
}
