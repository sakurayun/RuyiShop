package dypns

import (
	"context"
	"sync"
)

// Fake 内存验证码，单测用。key = scheme + ":" + phone。
type Fake struct {
	mu    sync.Mutex
	codes map[string]string
	sends int
}

func NewFake() *Fake {
	return &Fake{codes: map[string]string{}}
}

func (f *Fake) key(phone, scheme string) string { return scheme + ":" + phone }

func (f *Fake) Plant(phone, scheme, code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.codes[f.key(phone, scheme)] = code
}

func (f *Fake) SendCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sends
}

func (f *Fake) Configured() bool { return true }

func (f *Fake) Send(_ context.Context, phone, scheme, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sends++
	if _, ok := f.codes[f.key(phone, scheme)]; !ok {
		f.codes[f.key(phone, scheme)] = "000000"
	}
	return nil
}

func (f *Fake) Check(_ context.Context, phone, scheme, code string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.codes[f.key(phone, scheme)] == code && code != "", nil
}
