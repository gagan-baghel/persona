package kb

import (
	"container/list"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
)

// metaCacheMax is how many decoded meta.json files a Store keeps (metaCache): every chat and project of a large archive
// (8,051 chats and 2,114 projects on the hub measured in #21982), with room to grow. People are not kept: listing them
// is rare, and their tens of thousands of files would push the chats and projects out.
const metaCacheMax = 16384

// metaCache keeps the decoded meta.json of chats and projects (#21982). A listing (Store.Chats, Store.Projects) read
// and decoded every one of them at each call, tens of thousands of files a minute on a large archive. An entry is good
// while its file has the same size, modification time and (where there is one) inode, which one stat checks: every
// writer here replaces a file through a temporary file and a rename (writeFile), which gives it a new inode and time,
// and a file edited by hand or by another process changes at least its time or size. A read hands out a deep copy
// (cloneValue), so a caller that changes what it got changes neither the cache nor the next reader's copy. At most
// metaCacheMax entries; the one read longest ago goes first.
type metaCache struct {
	mu      sync.Mutex
	entries map[string]*metaEntry
	order   *list.List // paths, most recently read first
	// misses counts the reads that went to the file (tests).
	misses atomic.Int64
}

// metaEntry is one cached file: its stamp when it was read, and what it decoded to (never changed once stored).
// Chat and Project values are stored directly in typed to avoid reflection cloning on Store.Chats / Store.Projects.
type metaEntry struct {
	stamp metaStamp
	typed any
	value reflect.Value
	elem  *list.Element
}

// metaStamp is what tells one version of a file from another without reading it.
type metaStamp struct {
	size, mod int64
	inode     uint64
}

func stampOf(info fs.FileInfo) metaStamp {
	return metaStamp{size: info.Size(), mod: info.ModTime().UnixNano(), inode: fileInode(info)}
}

// get copies the entry for p into out when it was stored at stamp st with out's type.
func (m *metaCache) get(p string, st metaStamp, out any) bool {
	switch dst := out.(type) {
	case *Chat:
		m.mu.Lock()
		e, ok := m.entries[p]
		if !ok || e.stamp != st {
			m.mu.Unlock()
			return false
		}
		cached, ok := e.typed.(Chat)
		if !ok {
			m.mu.Unlock()
			return false
		}
		m.order.MoveToFront(e.elem)
		m.mu.Unlock()
		*dst = cloneChat(cached)
		return true
	case *Project:
		m.mu.Lock()
		e, ok := m.entries[p]
		if !ok || e.stamp != st {
			m.mu.Unlock()
			return false
		}
		cached, ok := e.typed.(Project)
		if !ok {
			m.mu.Unlock()
			return false
		}
		m.order.MoveToFront(e.elem)
		m.mu.Unlock()
		*dst = cloneProject(cached)
		return true
	}
	dst := reflect.ValueOf(out).Elem()
	m.mu.Lock()
	e, ok := m.entries[p]
	if !ok || e.stamp != st || e.typed != nil || e.value.Type() != dst.Type() {
		m.mu.Unlock()
		return false
	}
	m.order.MoveToFront(e.elem)
	v := e.value
	m.mu.Unlock()
	cloneInto(dst, v)
	return true
}

// put keeps a copy of *out as p's content at stamp st.
func (m *metaCache) put(p string, st metaStamp, out any) {
	var typed any
	var v reflect.Value
	switch src := out.(type) {
	case *Chat:
		typed = cloneChat(*src)
	case *Project:
		typed = cloneProject(*src)
	default:
		v = cloneValue(reflect.ValueOf(out).Elem())
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries, m.order = map[string]*metaEntry{}, list.New()
	}
	if e, ok := m.entries[p]; ok {
		e.stamp, e.typed, e.value = st, typed, v
		m.order.MoveToFront(e.elem)
		return
	}
	m.entries[p] = &metaEntry{stamp: st, typed: typed, value: v, elem: m.order.PushFront(p)}
	for len(m.entries) > metaCacheMax {
		oldest := m.order.Back()
		m.order.Remove(oldest)
		delete(m.entries, oldest.Value.(string))
	}
}

// drop forgets p (its file is gone).
func (m *metaCache) drop(p string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.entries[p]; ok {
		m.order.Remove(e.elem)
		delete(m.entries, p)
	}
}

// readMeta is readJSON for a chat's or project's meta.json through the store's cache (metaCache): one stat when the
// file is as it was last read, the read and decode otherwise.
func (s *Store) readMeta(p string, out any) (bool, error) {
	info, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		s.meta.drop(p)
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return readJSON(p, out)
	}
	st := stampOf(info)
	if s.meta.get(p, st, out) {
		return true, nil
	}
	s.meta.misses.Add(1)
	ok, err := readJSON(p, out)
	if ok && err == nil {
		s.meta.put(p, st, out)
	}
	return ok, err
}

// cloneValue is a deep copy of v (cloneInto).
func cloneValue(v reflect.Value) reflect.Value {
	out := reflect.New(v.Type()).Elem()
	cloneInto(out, v)
	return out
}

// cloneInto sets dst to a deep copy of src: what a pointer, slice, map or interface holds is copied too, so the copy
// shares nothing a caller could change. A struct is copied whole first (its unexported fields as they are: time.Time's
// location is never changed), then each exported field that holds references (deepFields) gets its own copy. Strings
// and other values that hold no references are copied as they are.
func cloneInto(dst, src reflect.Value) {
	switch src.Kind() {
	case reflect.Struct:
		dst.Set(src)
		for _, i := range deepFields(src.Type()) {
			cloneInto(dst.Field(i), src.Field(i))
		}
	case reflect.Pointer:
		if src.IsNil() {
			dst.Set(src)
			return
		}
		p := reflect.New(src.Type().Elem())
		cloneInto(p.Elem(), src.Elem())
		dst.Set(p)
	case reflect.Slice:
		if src.IsNil() {
			dst.Set(src)
			return
		}
		out := reflect.MakeSlice(src.Type(), src.Len(), src.Len())
		if needsDeep(src.Type().Elem()) {
			for i := range src.Len() {
				cloneInto(out.Index(i), src.Index(i))
			}
		} else {
			reflect.Copy(out, src)
		}
		dst.Set(out)
	case reflect.Array:
		dst.Set(src)
		if needsDeep(src.Type().Elem()) {
			for i := range src.Len() {
				cloneInto(dst.Index(i), src.Index(i))
			}
		}
	case reflect.Map:
		if src.IsNil() {
			dst.Set(src)
			return
		}
		out := reflect.MakeMapWithSize(src.Type(), src.Len())
		deep := needsDeep(src.Type().Elem())
		for it := src.MapRange(); it.Next(); {
			v := it.Value()
			if deep {
				v = cloneValue(v)
			}
			out.SetMapIndex(it.Key(), v)
		}
		dst.Set(out)
	case reflect.Interface:
		if src.IsNil() {
			dst.Set(src)
			return
		}
		dst.Set(cloneValue(src.Elem()))
	default:
		dst.Set(src)
	}
}

// deepFieldsOf caches deepFields by type.
var deepFieldsOf sync.Map // reflect.Type → []int

// deepFields are the indexes of t's exported fields whose values hold references (needsDeep), which a copy of a t must
// copy in turn.
func deepFields(t reflect.Type) []int {
	if f, ok := deepFieldsOf.Load(t); ok {
		return f.([]int)
	}
	var out []int // a struct cannot hold itself but through a pointer, which needsDeep answers without walking it
	for i := range t.NumField() {
		if f := t.Field(i); f.IsExported() && needsDeep(f.Type) {
			out = append(out, i)
		}
	}
	deepFieldsOf.Store(t, out)
	return out
}

// needsDeep reports whether a value of type t can share memory with its copy, so a deep copy must go into it.
func needsDeep(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		return true
	case reflect.Array:
		return needsDeep(t.Elem())
	case reflect.Struct:
		return len(deepFields(t)) > 0
	}
	return false
}
