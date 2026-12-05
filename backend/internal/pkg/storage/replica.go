package storage

import "context"

const BackendCOS = "cos"

type readerKey struct{}

// WithReader 只携带已认证的访问者，不从对象所有者推断灰度用户。
func WithReader(ctx context.Context, id uint) context.Context {
	return context.WithValue(ctx, readerKey{}, id)
}
func ReaderID(ctx context.Context) uint { id, _ := ctx.Value(readerKey{}).(uint); return id }

// ReadSelector 仅影响读取，不改变写入、删除、复制的主存储位置。
type ReadSelector interface {
	SelectRead(context.Context, string) Storage
	Cohort(context.Context) bool
}

func (m *Mux) SetReadSelector(r ReadSelector) { m.mu.Lock(); m.readSelector = r; m.mu.Unlock() }
func (m *Mux) ReplicaCohort(ctx context.Context) bool {
	m.mu.RLock()
	r := m.readSelector
	m.mu.RUnlock()
	return r != nil && r.Cohort(ctx)
}
func (m *Mux) LocateRead(ctx context.Context, key string) (string, Storage, ObjectRecord, error) {
	name, st, rec, err := m.Locate(ctx, key)
	if err != nil || name != BackendS3 {
		return name, st, rec, err
	}
	m.mu.RLock()
	r := m.readSelector
	m.mu.RUnlock()
	if r != nil {
		if replica := r.SelectRead(ctx, key); replica != nil {
			return BackendCOS, replica, rec, nil
		}
	}
	return name, st, rec, nil
}
