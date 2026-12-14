package youtube

import (
	"context"
	"sync"

	"github.com/nkapila6/postr/internal/post"
)

// Publisher routes each spec to the channel named in youtube.account,
// so one queue can hold posts for several channels.
type Publisher struct {
	mu      sync.Mutex
	clients map[string]*Client
}

func (p *Publisher) Publish(ctx context.Context, s *post.Spec, vars map[string]string) (post.Result, error) {
	name, err := Resolve(s.YouTube.Account)
	if err != nil {
		return post.Result{}, err
	}
	p.mu.Lock()
	c, ok := p.clients[name]
	if !ok {
		if c, err = Open(name); err != nil {
			p.mu.Unlock()
			return post.Result{}, err
		}
		if p.clients == nil {
			p.clients = map[string]*Client{}
		}
		p.clients[name] = c
	}
	p.mu.Unlock()
	return c.Publish(ctx, s, vars)
}
