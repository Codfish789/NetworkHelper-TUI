package client

import (
	"sync"
	"time"
)

// Provider dynamically tracks NetworkHelper-Core endpoint changes (such as Core restarts
// or rotated Bearer secrets) while reusing idle transports between refreshes.
type Provider struct {
	mu           sync.Mutex
	baseCfg      Config
	pinned       bool
	cur          *Client
	lastDesc     EndpointDescriptor
	lastChecked  time.Time
	minCheckStep time.Duration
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
		if desc, ok := Discover(baseCfg.DataDir); ok {
			p.lastDesc = desc
			p.cur = newFromBaseAndDesc(baseCfg, desc)
			p.lastChecked = time.Now()
			return p
		}
	}
	p.cur = New(baseCfg)
	p.lastChecked = time.Now()
	return p
}

func newFromBaseAndDesc(base Config, desc EndpointDescriptor) *Client {
	cfg := base
	cfg.HTTPURL = desc.HTTPURL
	cfg.IPCPath = desc.IPCPath
	if cfg.Secret == "" {
		cfg.Secret = desc.Secret
	}
	return New(cfg)
}

// Current returns the active Client, seamlessly refreshing if Core rotated its endpoint or secret.
func (p *Provider) Current() *Client {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pinned {
		return p.cur
	}
	now := time.Now()
	if now.Sub(p.lastChecked) < p.minCheckStep && p.cur != nil {
		return p.cur
	}
	p.lastChecked = now
	desc, ok := Discover(p.baseCfg.DataDir)
	if !ok {
		return p.cur
	}
	if desc.HTTPURL != p.lastDesc.HTTPURL ||
		desc.IPCPath != p.lastDesc.IPCPath ||
		desc.Secret != p.lastDesc.Secret ||
		desc.InstanceID != p.lastDesc.InstanceID {
		old := p.cur
		p.lastDesc = desc
		p.cur = newFromBaseAndDesc(p.baseCfg, desc)
		if old != nil {
			old.Close()
		}
	}
	return p.cur
}

// Refresh forces an immediate endpoint re-discovery and updates the active Client.
func (p *Provider) Refresh() *Client {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastChecked = time.Time{}
	if p.pinned {
		return p.cur
	}
	old := p.cur
	if desc, ok := Discover(p.baseCfg.DataDir); ok {
		p.lastDesc = desc
		p.cur = newFromBaseAndDesc(p.baseCfg, desc)
	} else {
		p.lastDesc = EndpointDescriptor{}
		p.cur = New(p.baseCfg)
	}
	p.lastChecked = time.Now()
	if old != nil {
		old.Close()
	}
	return p.cur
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

// Close releases the currently held Client transports.
func (p *Provider) Close() {
	p.mu.Lock()
	old := p.cur
	p.cur = nil
	p.mu.Unlock()
	if old != nil {
		old.Close()
	}
}
