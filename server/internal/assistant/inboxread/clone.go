// Package inboxread owns the Inbox's read-only snapshot boundary (Phase 3 Track I1, #34262).
//
// Every Inbox read that leaves the book goes through this package's operations so the
// caller never receives a mutable *InboxItem, an internal slice/map or the book's lock.
// The kernel is a structural deep copy: an Inbox item's reachable graph is plain
// JSON-shaped data (strings, numbers, times, pointers, slices and maps of the strong
// wire/record types), so one recursive copy covers the item, its Agent, suggestions,
// attempts, chains, mutes, translations and nested wire records without a second
// hand-maintained copier that could miss a field.
//
// The package imports neither the assistant root nor the book: the root applies
// Clone to its own InboxItem type and keeps the lock-held query operations. Keeping
// the kernel here makes the ownership direction root -> inboxread and lets the
// copy rules be unit-tested without a Service.
//
//persona:layer library
package inboxread

import "reflect"

// Clone returns a deep, fully independent copy of in. Scalar values are copied;
// pointers, interfaces, slices, arrays and maps are duplicated recursively, so
// mutating the result's reference fields never reaches the source. Unexported
// fields are copied as part of their struct value but are not rewritten through
// reflection; every field the Inbox snapshot exposes is exported, and the
// process-local unexported bookkeeping (attempt hashes, active flags) is stripped
// by the root's listed projection before a snapshot leaves the book. A nil
// pointer, map, slice or interface clones to the same nil kind.
func Clone[T any](in T) T {
	v := reflect.ValueOf(in)
	if !v.IsValid() {
		return in
	}
	return deepCopy(v).Interface().(T)
}

func deepCopy(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Ptr:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		cp := reflect.New(v.Elem().Type())
		cp.Elem().Set(deepCopy(v.Elem()))
		return cp
	case reflect.Interface:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		cp := reflect.New(v.Type()).Elem()
		cp.Set(deepCopy(v.Elem()))
		return cp
	case reflect.Struct:
		cp := reflect.New(v.Type()).Elem()
		cp.Set(v) // copies every field, including unexported scalars and time.Location pointers
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" {
				continue // unexported: the whole-struct copy already holds its value
			}
			// Recurse every exported field: a nested struct's slices and pointers
			// (for example an embedded offers block's Actions) must not stay shared.
			cp.Field(i).Set(deepCopy(v.Field(i)))
		}
		return cp
	case reflect.Slice:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		cp := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			cp.Index(i).Set(deepCopy(v.Index(i)))
		}
		return cp
	case reflect.Map:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		cp := reflect.MakeMapWithSize(v.Type(), v.Len())
		it := v.MapRange()
		for it.Next() {
			cp.SetMapIndex(deepCopy(it.Key()), deepCopy(it.Value()))
		}
		return cp
	case reflect.Array:
		cp := reflect.New(v.Type()).Elem()
		for i := 0; i < v.Len(); i++ {
			cp.Index(i).Set(deepCopy(v.Index(i)))
		}
		return cp
	default:
		return v
	}
}
