package zones

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/net/publicsuffix"
)

type Registry struct {
	mu    sync.Mutex
	apex  atomic.Pointer[[]string]
	names atomic.Pointer[[]string]
}

func New(apex, names []string) *Registry {
	r := &Registry{}
	configured := slices.Clone(apex)
	slices.Sort(configured)
	configured = slices.Compact(configured)
	r.apex.Store(&configured)
	all := append(slices.Clone(names), apex...)
	normalize(&all)
	r.names.Store(&all)
	return r
}

func normalize(names *[]string) {
	slices.SortFunc(*names, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	*names = slices.Compact(*names)
}

func (r *Registry) Resolve(host string) string {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, name := range *r.names.Load() {
		if host == name || strings.HasSuffix(host, "."+name) {
			return name
		}
	}
	return ""
}

func (r *Registry) ApexFor(name string) (string, error) {
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if !validHostname(name) {
		return "", fmt.Errorf("invalid zone name")
	}
	for _, apex := range *r.apex.Load() {
		if name != apex && strings.HasSuffix(name, "."+apex) {
			label := strings.TrimSuffix(name, "."+apex)
			if !validLabel(label) {
				return "", fmt.Errorf("zone must be one subdomain label below a configured domain")
			}
			return apex, nil
		}
	}
	return "", fmt.Errorf("zone must be below a configured apex domain")
}

func (r *Registry) Apexes() []string {
	return slices.Clone(*r.apex.Load())
}

func (r *Registry) IsApex(name string) bool {
	return slices.Contains(*r.apex.Load(), name)
}

func ValidateApex(name string, devHTTP bool) error {
	registrable, err := registrableRoot(name, devHTTP)
	if err != nil {
		return err
	}
	if registrable != name {
		return fmt.Errorf("domain must be a registrable root domain")
	}
	return nil
}

// ValidateDomain accepts a public hostname, including subdomains.
func ValidateDomain(name string, devHTTP bool) error {
	_, err := registrableRoot(name, devHTTP)
	return err
}

// registrableRoot uses ICANN suffixes, not private hosting boundaries: an
// operator can own a registrable domain that is itself a private suffix.
func registrableRoot(name string, devHTTP bool) (string, error) {
	if !validHostname(name) {
		return "", fmt.Errorf("invalid domain name")
	}
	candidate := name
	suffix, icann := publicsuffix.PublicSuffix(candidate)
	for !icann && strings.Contains(candidate, ".") {
		_, candidate, _ = strings.Cut(candidate, ".")
		suffix, icann = publicsuffix.PublicSuffix(candidate)
	}
	if !icann && !(devHTTP && suffix == "test") {
		return "", fmt.Errorf("domain must use a public registrar suffix")
	}
	if name == suffix {
		return "", fmt.Errorf("domain must have a registrable root domain")
	}
	parent := strings.TrimSuffix(name, "."+suffix)
	if i := strings.LastIndexByte(parent, '.'); i >= 0 {
		parent = parent[i+1:]
	}
	return parent + "." + suffix, nil
}

func (r *Registry) ValidateStored(names []string) error {
	for _, name := range names {
		if r.IsApex(name) {
			continue
		}
		if _, err := r.ApexFor(name); err != nil {
			return fmt.Errorf("stored zone %q: %w", name, err)
		}
	}
	return nil
}

func validHostname(name string) bool {
	if len(name) == 0 || len(name) > 253 {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if !validLabel(label) {
			return false
		}
	}
	return true
}

func validLabel(label string) bool {
	if len(label) == 0 || len(label) > 63 {
		return false
	}
	for i := 0; i < len(label); i++ {
		char := label[i]
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
			continue
		}
		if char != '-' || i == 0 || i == len(label)-1 {
			return false
		}
	}
	return true
}

func (r *Registry) Add(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := append(slices.Clone(*r.names.Load()), name)
	normalize(&names)
	r.names.Store(&names)
}

func (r *Registry) AddApex(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.Contains(*r.apex.Load(), name) {
		return
	}
	apex := append(slices.Clone(*r.apex.Load()), name)
	slices.Sort(apex)
	r.apex.Store(&apex)
	names := append(slices.Clone(*r.names.Load()), name)
	normalize(&names)
	r.names.Store(&names)
}

func (r *Registry) Remove(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.IsApex(name) {
		return
	}
	names := slices.DeleteFunc(slices.Clone(*r.names.Load()), func(candidate string) bool { return candidate == name })
	r.names.Store(&names)
}
