package provider

import "fmt"

type Registry struct {
	providers map[string]Provider
}

func NewRegistry() *Registry {
	return &Registry{
		providers: make(map[string]Provider),
	}
}

func (r *Registry) Register(name string, provider Provider) error {
	if _, exists := r.providers[name]; exists {
		return fmt.Errorf("auth provider '%s' is already registered", name)
	}

	r.providers[name] = provider
	return nil
}

func (r *Registry) Get(name string) (Provider, error) {
	provider, exists := r.providers[name]
	if !exists {
		return nil, fmt.Errorf("auth provider '%s' not found", name)
	}
	return provider, nil
}
