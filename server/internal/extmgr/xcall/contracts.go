// Package xcall routes versioned, host-authenticated JSON-RPC services between
// hub-hosted extensions. A Router starts disabled, owns no persistent storage,
// enforces strict request and response schemas, bounds call depth and
// deadlines, refuses node callers in v1, and fences target execution to an
// active hostmodule generation.
//
//persona:layer application
package xcall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/extension"
	hostcontract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Type aliases expose the contract wire shapes without adding application-layer records.
type (
	CallerIdentity     = extwire.XCallCallerIdentity
	InvokeParams       = extwire.XCallInvokeParams
	InvokeResult       = extwire.XCallInvokeResult
	DispatchParams     = extwire.XCallDispatchParams
	DispatchResult     = extwire.XCallDispatchResult
	WireError          = extwire.XCallError
	ErrorCode          = extwire.XCallErrorCode
	RuntimeKind        = extwire.XCallRuntimeKind
	SideEffect         = extwire.XCallSideEffect
	ServiceName        = extwire.XCallServiceName
	MethodName         = extwire.XCallMethodName
	InvocationID       = extwire.XCallInvocationID
	Generation         = extwire.XCallGeneration
	CallToken          = extwire.XCallCallToken
	Payload            = extwire.XCallPayload
	SchemaDocument     = extwire.XCallSchemaDocument
	Dependency         = extwire.XCallDependency
	MethodDeclaration  = extwire.XCallMethodDeclaration
	ServiceDeclaration = extwire.XCallServiceDeclaration
	CallerDeclaration  = extwire.XCallCallerDeclaration
)

// Sentinel errors categorize every host-level cross-extension RPC refusal.
var (
	ErrDisabled           = errors.New("xcall: service RPC is disabled")
	ErrInvalidRequest     = errors.New("xcall: invalid request")
	ErrInvalidResponse    = errors.New("xcall: invalid response")
	ErrNodeCallerRefused  = errors.New("xcall: node callers are not permitted")
	ErrDependencyRequired = errors.New("xcall: caller must declare a dependency on the target extension")
	ErrVersionMismatch    = errors.New("xcall: target version does not satisfy caller constraint")
	ErrServiceNotFound    = errors.New("xcall: target service is not declared")
	ErrMethodNotFound     = errors.New("xcall: target method is not declared")
	ErrCallerNotAllowed   = errors.New("xcall: caller is not permitted to invoke this method")
	ErrCycleDetected      = errors.New("xcall: recursive call cycle detected")
	ErrDepthExceeded      = errors.New("xcall: maximum call depth exceeded")
	ErrTimeout            = errors.New("xcall: call deadline exceeded")
	ErrTargetFenced       = errors.New("xcall: target generation fenced by upgrade or disable")
	ErrTargetUnavailable  = errors.New("xcall: target extension is unavailable")
	ErrHandlerFailed      = errors.New("xcall: target handler failed")
	// ErrCallTokenRequired means a caller has more than one in-flight incoming
	// dispatch and must name which one its nested call continues.
	ErrCallTokenRequired = errors.New("xcall: call_token is required to disambiguate concurrent in-flight calls")
	// ErrCallTokenInvalid means a call_token is unknown, ended, or bound to a
	// different authenticated caller.
	ErrCallTokenInvalid = errors.New("xcall: call_token is not an active host-issued call for this caller")
)

const (
	maxSchemaDepth   = 8
	maxPatternLength = 256
	maxRunLength     = 128
)

// Dispatcher delivers one host-authenticated JSON-RPC dispatch to a target extension runtime.
type Dispatcher interface {
	DispatchXCall(ctx context.Context, target wireids.ExtensionID, params DispatchParams) (DispatchResult, error)
}

// DispatcherFunc adapts a function to Dispatcher.
type DispatcherFunc func(ctx context.Context, target wireids.ExtensionID, params DispatchParams) (DispatchResult, error)

// DispatchXCall calls f.
func (f DispatcherFunc) DispatchXCall(ctx context.Context, target wireids.ExtensionID, params DispatchParams) (DispatchResult, error) {
	return f(ctx, target, params)
}

// CallerContext holds host-attested caller identity derived from the authenticated runtime transport.
// Callers cannot construct or forge fields from untrusted JSON input.
type CallerContext struct {
	extension  wireids.ExtensionID
	runtime    RuntimeKind
	generation Generation
	run        string
}

// NewCallerContext constructs a host-attested caller context for an extension runtime.
func NewCallerContext(extensionID wireids.ExtensionID, runtime RuntimeKind, generation Generation, run string) CallerContext {
	return CallerContext{
		extension:  extensionID,
		runtime:    runtime,
		generation: generation,
		run:        run,
	}
}

// Extension returns the host-attested caller extension identifier.
func (c CallerContext) Extension() wireids.ExtensionID { return c.extension }

// Runtime returns the host-attested execution plane of the caller.
func (c CallerContext) Runtime() RuntimeKind { return c.runtime }

// Generation returns the host-attested enablement generation of the caller.
func (c CallerContext) Generation() Generation { return c.generation }

// Run returns the host-attested process run identifier of the caller.
func (c CallerContext) Run() string { return c.run }

// CallError is a structured cross-extension RPC refusal or execution error.
type CallError struct {
	code      ErrorCode
	message   string
	retryable bool
	sentinel  error
	cause     error
}

// Code returns the closed host error code.
func (e *CallError) Code() ErrorCode { return e.code }

// Message returns a bounded human-readable summary without private payload data.
func (e *CallError) Message() string { return e.message }

// Retryable reports whether a caller may safely retry the call.
// Calls with external side effects are never marked retryable.
func (e *CallError) Retryable() bool { return e.retryable }

// Error formats the structured error.
func (e *CallError) Error() string {
	if e.message == "" {
		return string(e.code)
	}
	return fmt.Sprintf("%s: %s", e.code, e.message)
}

// Unwrap exposes the matching sentinel error and optional underlying cause.
func (e *CallError) Unwrap() []error {
	if e.cause == nil {
		return []error{e.sentinel}
	}
	return []error{e.sentinel, e.cause}
}

// ToWireError converts e into its wire-safe error payload.
func (e *CallError) ToWireError() WireError {
	return WireError{Code: e.code, Message: e.message, Retryable: e.retryable}
}

// RPCError converts e into a structured internal RPC error.
func (e *CallError) RPCError() *rpc.Error {
	data, _ := json.Marshal(e.ToWireError())
	return &rpc.Error{
		Code:    string(e.code),
		Message: e.message,
		Data:    data,
	}
}

func newCallError(code ErrorCode, sentinel error, message string, retryable bool, cause error) *CallError {
	return &CallError{
		code:      code,
		message:   message,
		retryable: retryable,
		sentinel:  sentinel,
		cause:     cause,
	}
}

type versionMatcher struct {
	any      bool
	exact    *extension.Version
	verRange *extension.VersionRange
}

func parseVersionConstraint(raw string) (versionMatcher, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return versionMatcher{any: true}, nil
	}
	if !strings.ContainsAny(trimmed, "<> ") {
		v, err := extension.ParseVersion(trimmed)
		if err != nil {
			return versionMatcher{}, err
		}
		return versionMatcher{exact: &v}, nil
	}
	r, err := extension.ParseVersionRange(trimmed)
	if err != nil {
		return versionMatcher{}, err
	}
	return versionMatcher{verRange: &r}, nil
}

func (m versionMatcher) allows(version string) bool {
	if m.any {
		return true
	}
	if m.exact != nil {
		v, err := extension.ParseVersion(version)
		return err == nil && v.Compare(*m.exact) == 0
	}
	if m.verRange != nil {
		return m.verRange.Allows(version)
	}
	return false
}

type compiledMethod struct {
	name           MethodName
	requestSchema  *compiledSchema
	responseSchema *compiledSchema
	allowedCallers map[wireids.ExtensionID]struct{}
	timeout        time.Duration
	sideEffect     SideEffect
}

type compiledService struct {
	name    ServiceName
	version string
	methods map[MethodName]*compiledMethod
}

func compileServiceDeclaration(decl ServiceDeclaration) (*compiledService, error) {
	if !hostcontract.ModuleExtensionID(decl.Extension).Valid() {
		return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid target extension ID", false, nil)
	}
	if _, err := extension.ParseVersion(decl.ExtensionVersion); err != nil {
		return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid target extension version", false, err)
	}
	if !decl.Service.Valid() {
		return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid service name", false, nil)
	}
	if _, err := extension.ParseVersion(decl.ServiceVersion); err != nil {
		return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid service version", false, err)
	}
	if len(decl.Methods) == 0 || len(decl.Methods) > extwire.XCallMaxMethodsPerService {
		return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "service must declare between 1 and 64 methods", false, nil)
	}
	methods := make(map[MethodName]*compiledMethod, len(decl.Methods))
	for _, m := range decl.Methods {
		if !m.Name.Valid() {
			return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid method name", false, nil)
		}
		if _, dup := methods[m.Name]; dup {
			return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "duplicate method declaration", false, nil)
		}
		if !m.SideEffect.Valid() {
			return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "method must declare a valid side_effect", false, nil)
		}
		if m.TimeoutMS <= 0 || time.Duration(m.TimeoutMS)*time.Millisecond > extwire.XCallMaxHostTimeout {
			return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "method timeout_ms must be between 1 and 30000", false, nil)
		}
		if len(m.AllowedCallers) == 0 || len(m.AllowedCallers) > extwire.XCallMaxAllowedCallers {
			return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "method must declare an explicit allowed_callers list", false, nil)
		}
		callers := make(map[wireids.ExtensionID]struct{}, len(m.AllowedCallers))
		for _, callerID := range m.AllowedCallers {
			if !hostcontract.ModuleExtensionID(callerID).Valid() {
				return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid allowed caller extension ID", false, nil)
			}
			if _, exists := callers[callerID]; exists {
				return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "duplicate caller in allowed_callers", false, nil)
			}
			callers[callerID] = struct{}{}
		}
		reqSchema, err := compileSchema(m.RequestSchema)
		if err != nil {
			return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, fmt.Sprintf("invalid request_schema for %s: %v", m.Name, err), false, err)
		}
		respSchema, err := compileSchema(m.ResponseSchema)
		if err != nil {
			return nil, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, fmt.Sprintf("invalid response_schema for %s: %v", m.Name, err), false, err)
		}
		methods[m.Name] = &compiledMethod{
			name:           m.Name,
			requestSchema:  reqSchema,
			responseSchema: respSchema,
			allowedCallers: callers,
			timeout:        time.Duration(m.TimeoutMS) * time.Millisecond,
			sideEffect:     m.SideEffect,
		}
	}
	return &compiledService{
		name:    decl.Service,
		version: decl.ServiceVersion,
		methods: methods,
	}, nil
}

// --- Strict bounded JSON parser and JSON Schema validator ---

const (
	jsonNull uint8 = iota
	jsonBool
	jsonNumber
	jsonString
	jsonArray
	jsonObject
)

type jsonEntry struct {
	key string
	val jsonNode
}

type jsonNode struct {
	kind    uint8
	boolVal bool
	numVal  float64
	isInt   bool
	rawNum  string
	strVal  string
	items   []jsonNode
	entries []jsonEntry
}

func (n jsonNode) get(key string) (jsonNode, bool) {
	for _, entry := range n.entries {
		if entry.key == key {
			return entry.val, true
		}
	}
	return jsonNode{}, false
}

func (n jsonNode) canonical() string {
	switch n.kind {
	case jsonNull:
		return "null"
	case jsonBool:
		if n.boolVal {
			return "true"
		}
		return "false"
	case jsonNumber:
		return "n:" + strconv.FormatFloat(n.numVal, 'g', -1, 64)
	case jsonString:
		b, _ := json.Marshal(n.strVal)
		return string(b)
	case jsonArray:
		var buf strings.Builder
		buf.WriteByte('[')
		for i, item := range n.items {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.WriteString(item.canonical())
		}
		buf.WriteByte(']')
		return buf.String()
	case jsonObject:
		keys := make([]string, len(n.entries))
		byKey := make(map[string]jsonNode, len(n.entries))
		for i, e := range n.entries {
			keys[i] = e.key
			byKey[e.key] = e.val
		}
		slices.Sort(keys)
		var buf strings.Builder
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			buf.Write(kb)
			buf.WriteByte(':')
			buf.WriteString(byKey[k].canonical())
		}
		buf.WriteByte('}')
		return buf.String()
	default:
		return ""
	}
}

func (n jsonNode) equal(other jsonNode) bool {
	if n.kind != other.kind {
		return false
	}
	switch n.kind {
	case jsonNull:
		return true
	case jsonBool:
		return n.boolVal == other.boolVal
	case jsonNumber:
		return n.numVal == other.numVal
	case jsonString:
		return n.strVal == other.strVal
	case jsonArray:
		if len(n.items) != len(other.items) {
			return false
		}
		for i := range n.items {
			if !n.items[i].equal(other.items[i]) {
				return false
			}
		}
		return true
	case jsonObject:
		if len(n.entries) != len(other.entries) {
			return false
		}
		for _, entry := range n.entries {
			ov, ok := other.get(entry.key)
			if !ok || !entry.val.equal(ov) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func parseJSONStrict(raw []byte, maxBytes int) (jsonNode, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return jsonNode{}, errors.New("empty JSON document")
	}
	if len(raw) > maxBytes {
		return jsonNode{}, fmt.Errorf("JSON document exceeds %d bytes", maxBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	node, err := decodeJSONNode(dec, 0)
	if err != nil {
		return jsonNode{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return jsonNode{}, errors.New("unexpected trailing JSON data")
	}
	return node, nil
}

func decodeJSONNode(dec *json.Decoder, depth int) (jsonNode, error) {
	if depth > maxSchemaDepth {
		return jsonNode{}, errors.New("JSON nesting depth exceeded")
	}
	tok, err := dec.Token()
	if err != nil {
		return jsonNode{}, err
	}
	switch v := tok.(type) {
	case nil:
		return jsonNode{kind: jsonNull}, nil
	case bool:
		return jsonNode{kind: jsonBool, boolVal: v}, nil
	case string:
		if !utf8.ValidString(v) {
			return jsonNode{}, errors.New("invalid UTF-8 string")
		}
		return jsonNode{kind: jsonString, strVal: v}, nil
	case json.Number:
		raw := v.String()
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return jsonNode{}, errors.New("invalid JSON number")
		}
		isInt := !strings.ContainsAny(raw, ".eE")
		if !isInt && math.Trunc(f) == f {
			isInt = true
		}
		return jsonNode{kind: jsonNumber, numVal: f, isInt: isInt, rawNum: raw}, nil
	case json.Delim:
		switch v {
		case '[':
			items := make([]jsonNode, 0)
			for dec.More() {
				item, err := decodeJSONNode(dec, depth+1)
				if err != nil {
					return jsonNode{}, err
				}
				items = append(items, item)
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim(']') {
				return jsonNode{}, errors.New("malformed JSON array")
			}
			return jsonNode{kind: jsonArray, items: items}, nil
		case '{':
			entries := make([]jsonEntry, 0)
			seen := make(map[string]struct{})
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return jsonNode{}, err
				}
				key, ok := keyTok.(string)
				if !ok {
					return jsonNode{}, errors.New("JSON object key must be a string")
				}
				if _, dup := seen[key]; dup {
					return jsonNode{}, fmt.Errorf("duplicate JSON key %q", key)
				}
				seen[key] = struct{}{}
				val, err := decodeJSONNode(dec, depth+1)
				if err != nil {
					return jsonNode{}, err
				}
				entries = append(entries, jsonEntry{key: key, val: val})
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim('}') {
				return jsonNode{}, errors.New("malformed JSON object")
			}
			return jsonNode{kind: jsonObject, entries: entries}, nil
		default:
			return jsonNode{}, errors.New("unexpected JSON delimiter")
		}
	default:
		return jsonNode{}, errors.New("unsupported JSON token")
	}
}

type compiledSchema struct {
	root *schemaNode
}

type schemaNode struct {
	typ         string
	properties  map[string]*schemaNode
	required    []string
	hasMinProps bool
	minProps    int
	hasMaxProps bool
	maxProps    int
	items       *schemaNode
	hasMinItems bool
	minItems    int
	hasMaxItems bool
	maxItems    int
	uniqueItems bool
	hasMinLen   bool
	minLen      int
	hasMaxLen   bool
	maxLen      int
	pattern     *regexp.Regexp
	hasMinimum  bool
	minimum     float64
	hasMaximum  bool
	maximum     float64
	hasConst    bool
	constVal    jsonNode
	enumVals    []jsonNode
}

func compileSchema(doc SchemaDocument) (*compiledSchema, error) {
	node, err := parseJSONStrict([]byte(doc), extwire.XCallMaxSchemaBytes)
	if err != nil {
		return nil, err
	}
	if node.kind != jsonObject {
		return nil, errors.New("schema must be a JSON object")
	}
	root, err := compileSchemaNode(node, 0, true)
	if err != nil {
		return nil, err
	}
	if root.typ != "object" {
		return nil, errors.New("root schema must declare type \"object\"")
	}
	if root.properties == nil {
		return nil, errors.New("root object schema must declare properties")
	}
	return &compiledSchema{root: root}, nil
}

func compileSchemaNode(node jsonNode, depth int, isRoot bool) (*schemaNode, error) {
	if depth > maxSchemaDepth {
		return nil, errors.New("schema nesting depth exceeded")
	}
	if node.kind != jsonObject {
		return nil, errors.New("schema node must be a JSON object")
	}
	out := &schemaNode{}
	for _, entry := range node.entries {
		switch entry.key {
		case "$schema", "$id":
			if !isRoot || entry.val.kind != jsonString {
				return nil, fmt.Errorf("invalid %s keyword", entry.key)
			}
		case "title", "description", "format":
			if entry.val.kind != jsonString {
				return nil, fmt.Errorf("%s must be a string", entry.key)
			}
		case "type":
			if entry.val.kind != jsonString {
				return nil, errors.New("type must be a string")
			}
			switch entry.val.strVal {
			case "object", "array", "string", "integer", "number", "boolean", "null":
				out.typ = entry.val.strVal
			default:
				return nil, fmt.Errorf("unsupported schema type %q", entry.val.strVal)
			}
		case "additionalProperties":
			if entry.val.kind != jsonBool || entry.val.boolVal {
				return nil, errors.New("additionalProperties must be false")
			}
		case "properties":
			if entry.val.kind != jsonObject {
				return nil, errors.New("properties must be an object")
			}
			props := make(map[string]*schemaNode, len(entry.val.entries))
			for _, prop := range entry.val.entries {
				compiled, err := compileSchemaNode(prop.val, depth+1, false)
				if err != nil {
					return nil, fmt.Errorf("property %q: %w", prop.key, err)
				}
				props[prop.key] = compiled
			}
			out.properties = props
		case "required":
			if entry.val.kind != jsonArray {
				return nil, errors.New("required must be an array of property names")
			}
			seen := make(map[string]struct{}, len(entry.val.items))
			req := make([]string, 0, len(entry.val.items))
			for _, item := range entry.val.items {
				if item.kind != jsonString || item.strVal == "" {
					return nil, errors.New("required entries must be nonempty strings")
				}
				if _, dup := seen[item.strVal]; dup {
					return nil, fmt.Errorf("duplicate required property %q", item.strVal)
				}
				seen[item.strVal] = struct{}{}
				req = append(req, item.strVal)
			}
			out.required = req
		case "minProperties":
			v, err := nonNegativeInt(entry.val, "minProperties")
			if err != nil {
				return nil, err
			}
			out.hasMinProps, out.minProps = true, v
		case "maxProperties":
			v, err := nonNegativeInt(entry.val, "maxProperties")
			if err != nil {
				return nil, err
			}
			out.hasMaxProps, out.maxProps = true, v
		case "items":
			compiled, err := compileSchemaNode(entry.val, depth+1, false)
			if err != nil {
				return nil, fmt.Errorf("items: %w", err)
			}
			out.items = compiled
		case "minItems":
			v, err := nonNegativeInt(entry.val, "minItems")
			if err != nil {
				return nil, err
			}
			out.hasMinItems, out.minItems = true, v
		case "maxItems":
			v, err := nonNegativeInt(entry.val, "maxItems")
			if err != nil {
				return nil, err
			}
			out.hasMaxItems, out.maxItems = true, v
		case "uniqueItems":
			if entry.val.kind != jsonBool {
				return nil, errors.New("uniqueItems must be a boolean")
			}
			out.uniqueItems = entry.val.boolVal
		case "minLength":
			v, err := nonNegativeInt(entry.val, "minLength")
			if err != nil {
				return nil, err
			}
			out.hasMinLen, out.minLen = true, v
		case "maxLength":
			v, err := nonNegativeInt(entry.val, "maxLength")
			if err != nil {
				return nil, err
			}
			out.hasMaxLen, out.maxLen = true, v
		case "pattern":
			if entry.val.kind != jsonString || len(entry.val.strVal) > maxPatternLength {
				return nil, errors.New("pattern must be a bounded string")
			}
			re, err := regexp.Compile(entry.val.strVal)
			if err != nil {
				return nil, fmt.Errorf("invalid pattern: %w", err)
			}
			out.pattern = re
		case "minimum":
			if entry.val.kind != jsonNumber {
				return nil, errors.New("minimum must be a number")
			}
			out.hasMinimum, out.minimum = true, entry.val.numVal
		case "maximum":
			if entry.val.kind != jsonNumber {
				return nil, errors.New("maximum must be a number")
			}
			out.hasMaximum, out.maximum = true, entry.val.numVal
		case "const":
			out.hasConst, out.constVal = true, entry.val
		case "enum":
			if entry.val.kind != jsonArray || len(entry.val.items) == 0 {
				return nil, errors.New("enum must be a non-empty array")
			}
			out.enumVals = entry.val.items
		default:
			return nil, fmt.Errorf("unsupported schema keyword %q", entry.key)
		}
	}
	if out.typ == "" {
		return nil, errors.New("schema node must declare type")
	}
	if out.typ == "object" {
		if out.properties == nil {
			out.properties = map[string]*schemaNode{}
		}
		for _, req := range out.required {
			if _, ok := out.properties[req]; !ok {
				return nil, fmt.Errorf("required property %q is not declared in properties", req)
			}
		}
		if out.hasMinProps && out.hasMaxProps && out.minProps > out.maxProps {
			return nil, errors.New("minProperties exceeds maxProperties")
		}
	}
	if out.typ == "array" {
		if out.items == nil {
			return nil, errors.New("array schema must declare items")
		}
		if out.hasMinItems && out.hasMaxItems && out.minItems > out.maxItems {
			return nil, errors.New("minItems exceeds maxItems")
		}
	}
	if out.hasMinLen && out.hasMaxLen && out.minLen > out.maxLen {
		return nil, errors.New("minLength exceeds maxLength")
	}
	if out.hasMinimum && out.hasMaximum && out.minimum > out.maximum {
		return nil, errors.New("minimum exceeds maximum")
	}
	return out, nil
}

func nonNegativeInt(node jsonNode, keyword string) (int, error) {
	if node.kind != jsonNumber || !node.isInt || node.numVal < 0 || node.numVal > float64(math.MaxInt32) {
		return 0, fmt.Errorf("%s must be a non-negative integer", keyword)
	}
	return int(node.numVal), nil
}

func (s *compiledSchema) validate(payload Payload) error {
	node, err := parseJSONStrict([]byte(payload), extwire.XCallMaxPayloadBytes)
	if err != nil {
		return err
	}
	return s.root.validate(node, "$")
}

func (s *schemaNode) validate(node jsonNode, at string) error {
	switch s.typ {
	case "null":
		if node.kind != jsonNull {
			return fmt.Errorf("%s: expected null", at)
		}
	case "boolean":
		if node.kind != jsonBool {
			return fmt.Errorf("%s: expected boolean", at)
		}
	case "integer":
		if node.kind != jsonNumber || !node.isInt {
			return fmt.Errorf("%s: expected integer", at)
		}
		if s.hasMinimum && node.numVal < s.minimum {
			return fmt.Errorf("%s: below minimum", at)
		}
		if s.hasMaximum && node.numVal > s.maximum {
			return fmt.Errorf("%s: above maximum", at)
		}
	case "number":
		if node.kind != jsonNumber {
			return fmt.Errorf("%s: expected number", at)
		}
		if s.hasMinimum && node.numVal < s.minimum {
			return fmt.Errorf("%s: below minimum", at)
		}
		if s.hasMaximum && node.numVal > s.maximum {
			return fmt.Errorf("%s: above maximum", at)
		}
	case "string":
		if node.kind != jsonString {
			return fmt.Errorf("%s: expected string", at)
		}
		n := utf8.RuneCountInString(node.strVal)
		if s.hasMinLen && n < s.minLen {
			return fmt.Errorf("%s: shorter than minLength", at)
		}
		if s.hasMaxLen && n > s.maxLen {
			return fmt.Errorf("%s: longer than maxLength", at)
		}
		if s.pattern != nil && !s.pattern.MatchString(node.strVal) {
			return fmt.Errorf("%s: does not match pattern", at)
		}
	case "array":
		if node.kind != jsonArray {
			return fmt.Errorf("%s: expected array", at)
		}
		if s.hasMinItems && len(node.items) < s.minItems {
			return fmt.Errorf("%s: fewer than minItems", at)
		}
		if s.hasMaxItems && len(node.items) > s.maxItems {
			return fmt.Errorf("%s: more than maxItems", at)
		}
		var seen map[string]struct{}
		if s.uniqueItems {
			seen = make(map[string]struct{}, len(node.items))
		}
		for i, item := range node.items {
			if err := s.items.validate(item, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
			if seen != nil {
				key := item.canonical()
				if _, dup := seen[key]; dup {
					return fmt.Errorf("%s[%d]: duplicate item", at, i)
				}
				seen[key] = struct{}{}
			}
		}
	case "object":
		if node.kind != jsonObject {
			return fmt.Errorf("%s: expected object", at)
		}
		if s.hasMinProps && len(node.entries) < s.minProps {
			return fmt.Errorf("%s: fewer than minProperties", at)
		}
		if s.hasMaxProps && len(node.entries) > s.maxProps {
			return fmt.Errorf("%s: more than maxProperties", at)
		}
		for _, entry := range node.entries {
			propSchema, ok := s.properties[entry.key]
			if !ok {
				return fmt.Errorf("%s.%s: unknown property", at, entry.key)
			}
			if err := propSchema.validate(entry.val, at+"."+entry.key); err != nil {
				return err
			}
		}
		for _, req := range s.required {
			if _, ok := node.get(req); !ok {
				return fmt.Errorf("%s.%s: required property missing", at, req)
			}
		}
	}
	if s.hasConst && !node.equal(s.constVal) {
		return fmt.Errorf("%s: does not match const", at)
	}
	if len(s.enumVals) > 0 {
		matched := false
		for _, candidate := range s.enumVals {
			if node.equal(candidate) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s: not in enum", at)
		}
	}
	return nil
}

// decodeInvokeEnvelope strictly decodes a caller's raw xcall.invoke request,
// refusing unknown fields such as spoofed caller identity attributes.
func decodeInvokeEnvelope(raw json.RawMessage) (InvokeParams, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return InvokeParams{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "empty invoke params", false, nil)
	}
	if len(raw) > extwire.XCallMaxPayloadBytes+4096 {
		return InvokeParams{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invoke envelope exceeds size limit", false, nil)
	}
	// Reject duplicate keys at the outer envelope layer before typed decoding.
	root, err := parseJSONStrict(raw, extwire.XCallMaxPayloadBytes+4096)
	if err != nil || root.kind != jsonObject {
		return InvokeParams{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invoke params must be a strict JSON object", false, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var req InvokeParams
	if err := dec.Decode(&req); err != nil {
		return InvokeParams{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invoke params rejected by strict envelope schema", false, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return InvokeParams{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "unexpected trailing data in invoke params", false, err)
	}
	return req, nil
}
