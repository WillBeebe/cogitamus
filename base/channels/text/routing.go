package text

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strconv"
	"unicode/utf8"

	"github.com/WillBeebe/cogitamus/base/channels"
)

var (
	ErrInvalidRoutingJSON = errors.New("text: invalid machine routing JSON object")
)

// FieldType identifies the exact JSON value type observed for a routing field,
// distinguishing integer numbers from floating-point numbers.
type FieldType string

const (
	FieldNull   FieldType = "null"
	FieldBool   FieldType = "bool"
	FieldInt    FieldType = "int"
	FieldFloat  FieldType = "float"
	FieldString FieldType = "string"
	FieldArray  FieldType = "array"
	FieldObject FieldType = "object"
)

// RoutingEvent represents a Channel 1 machine routing observation. It separates
// routing metadata (Priority, Model, Route, Context) from Channel 0 dialogue,
// preserves exact original serialized bytes, field types, and unknown routing
// keys, and has zero command execution authority (ObservationOnly is always true).
type RoutingEvent struct {
	Domain          channels.Domain
	Priority        int
	HasPriority     bool
	PriorityRaw     json.RawMessage
	Model           string
	ModelRaw        json.RawMessage
	Route           string
	RouteRaw        json.RawMessage
	Context         map[string]any
	ContextRaw      json.RawMessage
	Unknown         map[string]json.RawMessage
	FieldTypes      map[string]FieldType
	KeyOrder        []string
	Raw             []byte
	ObservationOnly bool
}

// IsObservationOnly reports whether this routing event is strictly a passive
// non-executable observation.
func (e RoutingEvent) IsObservationOnly() bool {
	return e.ObservationOnly && !e.CanExecute()
}

// CanExecute always returns false; machine routing observations have zero
// command execution authority.
func (RoutingEvent) CanExecute() bool { return false }

// ParseRouting validates raw as strict UTF-8 and a single JSON object,
// extracting Priority, Model, Route, Context, all unknown routing keys, and exact
// JSON field types while preserving the exact original serialized bytes in Raw.
func ParseRouting(raw []byte) (RoutingEvent, error) {
	if len(raw) == 0 {
		return RoutingEvent{}, ErrEmptyInput
	}
	if !utf8.Valid(raw) {
		return RoutingEvent{}, ErrInvalidUTF8
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return RoutingEvent{}, fmt.Errorf("%w: %v", ErrInvalidRoutingJSON, err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return RoutingEvent{}, fmt.Errorf("%w: expected JSON object", ErrInvalidRoutingJSON)
	}

	ev := RoutingEvent{
		Domain:          channels.Routing,
		Unknown:         make(map[string]json.RawMessage),
		FieldTypes:      make(map[string]FieldType),
		Raw:             slices.Clone(raw),
		ObservationOnly: true,
	}
	seenKeys := make(map[string]struct{})

	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return RoutingEvent{}, fmt.Errorf("%w: %v", ErrInvalidRoutingJSON, err)
		}
		key, ok := kTok.(string)
		if !ok {
			return RoutingEvent{}, fmt.Errorf("%w: expected string key", ErrInvalidRoutingJSON)
		}
		if _, dup := seenKeys[key]; dup {
			return RoutingEvent{}, fmt.Errorf("%w: duplicate key %q", ErrInvalidRoutingJSON, key)
		}
		seenKeys[key] = struct{}{}

		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return RoutingEvent{}, fmt.Errorf("%w: field %q: %v", ErrInvalidRoutingJSON, key, err)
		}
		ft, err := classifyJSONField(val)
		if err != nil {
			return RoutingEvent{}, fmt.Errorf("%w: field %q: %v", ErrInvalidRoutingJSON, key, err)
		}
		ev.KeyOrder = append(ev.KeyOrder, key)
		ev.FieldTypes[key] = ft

		switch key {
		case "priority":
			ev.PriorityRaw = slices.Clone(val)
			if ft == FieldInt {
				trimmed := bytes.TrimSpace(val)
				if n, err := strconv.ParseInt(string(trimmed), 10, 0); err == nil {
					ev.Priority = int(n)
					ev.HasPriority = true
				}
			}
		case "model":
			ev.ModelRaw = slices.Clone(val)
			if ft == FieldString {
				var s string
				if err := json.Unmarshal(val, &s); err != nil {
					return RoutingEvent{}, fmt.Errorf("%w: model: %v", ErrInvalidRoutingJSON, err)
				}
				ev.Model = s
			}
		case "route":
			ev.RouteRaw = slices.Clone(val)
			if ft == FieldString {
				var s string
				if err := json.Unmarshal(val, &s); err != nil {
					return RoutingEvent{}, fmt.Errorf("%w: route: %v", ErrInvalidRoutingJSON, err)
				}
				ev.Route = s
			} else {
				var buf bytes.Buffer
				if err := json.Compact(&buf, val); err == nil {
					ev.Route = buf.String()
				}
			}
		case "context":
			ev.ContextRaw = slices.Clone(val)
			if ft == FieldObject {
				ctxDec := json.NewDecoder(bytes.NewReader(val))
				ctxDec.UseNumber()
				var ctxMap map[string]any
				if err := ctxDec.Decode(&ctxMap); err != nil {
					return RoutingEvent{}, fmt.Errorf("%w: context: %v", ErrInvalidRoutingJSON, err)
				}
				ev.Context = ctxMap
			}
		case "observation_only":
			if ft != FieldBool {
				return RoutingEvent{}, fmt.Errorf("%w: observation_only must be boolean true", ErrNonObservationRejected)
			}
			var obs bool
			if err := json.Unmarshal(val, &obs); err != nil || !obs {
				return RoutingEvent{}, fmt.Errorf("%w: observation_only=false is prohibited", ErrNonObservationRejected)
			}
		default:
			ev.Unknown[key] = slices.Clone(val)
		}
	}

	endTok, err := dec.Token()
	if err != nil {
		return RoutingEvent{}, fmt.Errorf("%w: %v", ErrInvalidRoutingJSON, err)
	}
	if d, ok := endTok.(json.Delim); !ok || d != '}' {
		return RoutingEvent{}, fmt.Errorf("%w: expected closing brace", ErrInvalidRoutingJSON)
	}
	if _, err := dec.Token(); err != io.EOF {
		return RoutingEvent{}, fmt.Errorf("%w: trailing tokens after JSON object", ErrInvalidRoutingJSON)
	}
	return ev, nil
}

func classifyJSONField(val json.RawMessage) (FieldType, error) {
	trimmed := bytes.TrimSpace(val)
	if len(trimmed) == 0 {
		return "", errors.New("empty JSON value")
	}
	switch trimmed[0] {
	case 'n':
		if bytes.Equal(trimmed, []byte("null")) {
			return FieldNull, nil
		}
	case 't', 'f':
		if bytes.Equal(trimmed, []byte("true")) || bytes.Equal(trimmed, []byte("false")) {
			return FieldBool, nil
		}
	case '"':
		return FieldString, nil
	case '[':
		return FieldArray, nil
	case '{':
		return FieldObject, nil
	default:
		if trimmed[0] == '-' || (trimmed[0] >= '0' && trimmed[0] <= '9') {
			if bytes.ContainsAny(trimmed, ".eE") {
				return FieldFloat, nil
			}
			return FieldInt, nil
		}
	}
	return "", errors.New("unrecognized JSON value")
}

// MarshalRouting returns the exact serialized UTF-8 bytes for ev. When ev.Raw
// is already populated, MarshalRouting validates and returns an exact clone of
// ev.Raw without altering key order, number formatting, whitespace, or unknown keys.
func MarshalRouting(ev RoutingEvent) ([]byte, error) {
	if len(ev.Raw) > 0 {
		if _, err := ParseRouting(ev.Raw); err != nil {
			return nil, err
		}
		return slices.Clone(ev.Raw), nil
	}

	var buf bytes.Buffer
	buf.WriteByte('{')

	writeField := func(first bool, key string, rawVal []byte) {
		if !first {
			buf.WriteByte(',')
		}
		kb, _ := json.Marshal(key)
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(rawVal)
	}

	marshalJSONNoEscape := func(v any) ([]byte, error) {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return nil, err
		}
		return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
	}

	var prioBytes []byte
	if len(ev.PriorityRaw) > 0 {
		if _, err := classifyJSONField(ev.PriorityRaw); err != nil || !json.Valid(ev.PriorityRaw) {
			return nil, fmt.Errorf("%w: invalid PriorityRaw", ErrInvalidRoutingJSON)
		}
		prioBytes = bytes.TrimSpace(ev.PriorityRaw)
	} else {
		prioBytes = []byte(strconv.Itoa(ev.Priority))
	}
	writeField(true, "priority", prioBytes)

	var modelBytes []byte
	if len(ev.ModelRaw) > 0 && ev.Model == "" {
		if _, err := classifyJSONField(ev.ModelRaw); err != nil || !json.Valid(ev.ModelRaw) {
			return nil, fmt.Errorf("%w: invalid ModelRaw", ErrInvalidRoutingJSON)
		}
		modelBytes = bytes.TrimSpace(ev.ModelRaw)
	} else {
		var err error
		modelBytes, err = marshalJSONNoEscape(ev.Model)
		if err != nil {
			return nil, err
		}
	}
	writeField(false, "model", modelBytes)

	var routeBytes []byte
	if len(ev.RouteRaw) > 0 && ev.Route == "" {
		if _, err := classifyJSONField(ev.RouteRaw); err != nil || !json.Valid(ev.RouteRaw) {
			return nil, fmt.Errorf("%w: invalid RouteRaw", ErrInvalidRoutingJSON)
		}
		routeBytes = bytes.TrimSpace(ev.RouteRaw)
	} else {
		var err error
		routeBytes, err = marshalJSONNoEscape(ev.Route)
		if err != nil {
			return nil, err
		}
	}
	writeField(false, "route", routeBytes)

	var ctxBytes []byte
	if len(ev.ContextRaw) > 0 && ev.Context == nil {
		if ft, err := classifyJSONField(ev.ContextRaw); err != nil || ft != FieldObject || !json.Valid(ev.ContextRaw) {
			return nil, fmt.Errorf("%w: invalid ContextRaw", ErrInvalidRoutingJSON)
		}
		ctxBytes = bytes.TrimSpace(ev.ContextRaw)
	} else if ev.Context != nil {
		var err error
		ctxBytes, err = marshalJSONNoEscape(ev.Context)
		if err != nil {
			return nil, err
		}
	} else {
		ctxBytes = []byte("{}")
	}
	writeField(false, "context", ctxBytes)
	writeField(false, "observation_only", []byte("true"))

	if len(ev.Unknown) > 0 {
		keys := slices.Collect(maps.Keys(ev.Unknown))
		sort.Strings(keys)
		for _, k := range keys {
			switch k {
			case "priority", "model", "route", "context", "observation_only":
				return nil, fmt.Errorf("%w: unknown key %q collides with reserved routing field", ErrInvalidRoutingJSON, k)
			}
			rawVal := ev.Unknown[k]
			if !utf8.ValidString(k) || !utf8.Valid(rawVal) || !json.Valid(rawVal) {
				return nil, fmt.Errorf("%w: invalid JSON in unknown key %q", ErrInvalidRoutingJSON, k)
			}
			var comp bytes.Buffer
			if err := json.Compact(&comp, rawVal); err != nil {
				return nil, fmt.Errorf("%w: compact unknown key %q: %v", ErrInvalidRoutingJSON, k, err)
			}
			writeField(false, k, comp.Bytes())
		}
	}

	buf.WriteByte('}')
	out := buf.Bytes()
	if _, err := ParseRouting(out); err != nil {
		return nil, err
	}
	return out, nil
}

// RoutingAdapter implements Channel 1 (Routing) lossless machine-event
// serialization, field-type and unknown-key preservation, UTF-8 fragmentation,
// and scheduler Analyze integration.
type RoutingAdapter struct {
	codec      Codec
	fragmenter *Fragmenter
}

// NewRoutingAdapter constructs a Channel 1 Routing adapter bound to codec.
func NewRoutingAdapter(codec Codec) (*RoutingAdapter, error) {
	if codec == nil {
		return nil, ErrNilCodec
	}
	frag, err := NewFragmenter(codec, MaxWindowTokens, 0)
	if err != nil {
		return nil, err
	}
	return &RoutingAdapter{
		codec:      codec,
		fragmenter: frag,
	}, nil
}

// Codec returns the explicit codec configured on this adapter.
func (a *RoutingAdapter) Codec() Codec {
	if a == nil {
		return nil
	}
	return a.codec
}

// Encode validates ev (preserving ev.Raw verbatim if provided) and encodes the
// serialized UTF-8 bytes onto a packed eight-lane million-address window.
func (a *RoutingAdapter) Encode(ev RoutingEvent) ([]uint32, error) {
	if a == nil || a.codec == nil {
		return nil, ErrNilCodec
	}
	raw, err := MarshalRouting(ev)
	if err != nil {
		return nil, err
	}
	return EncodeWindow(a.codec, raw)
}

// EncodeRaw validates serialized JSON routing bytes and encodes them verbatim
// onto a packed eight-lane million-address window without modifying bytes.
func (a *RoutingAdapter) EncodeRaw(raw []byte) ([]uint32, error) {
	if a == nil || a.codec == nil {
		return nil, ErrNilCodec
	}
	if _, err := ParseRouting(raw); err != nil {
		return nil, err
	}
	return EncodeWindow(a.codec, raw)
}

// Decode unpacks a Channel 1 carrier window and reconstructs the RoutingEvent,
// preserving exact original bytes, field types, unknown keys, and ObservationOnly.
func (a *RoutingAdapter) Decode(window []uint32) (RoutingEvent, error) {
	if a == nil || a.codec == nil {
		return RoutingEvent{}, ErrNilCodec
	}
	raw, err := DecodeWindow(a.codec, window)
	if err != nil {
		return RoutingEvent{}, err
	}
	return ParseRouting(raw)
}

// Fragment splits an oversized serialized routing event at UTF-8 character
// boundaries so each fragment window is <= 1,152 IDs.
func (a *RoutingAdapter) Fragment(messageID string, ev RoutingEvent) ([]FragmentWindow, error) {
	if a == nil || a.fragmenter == nil {
		return nil, ErrNilCodec
	}
	raw, err := MarshalRouting(ev)
	if err != nil {
		return nil, err
	}
	return a.fragmenter.FragmentWindows(messageID, raw)
}

// Reassemble decodes and reassembles fragmented Channel 1 carrier windows using r
// and returns the reconstructed RoutingEvent once all fragments have arrived.
func (a *RoutingAdapter) Reassemble(r *Reassembler, frag Fragment, window []uint32) (RoutingEvent, bool, error) {
	if a == nil || a.codec == nil {
		return RoutingEvent{}, false, ErrNilCodec
	}
	if r == nil {
		return RoutingEvent{}, false, ErrInvalidFragment
	}
	raw, err := DecodeWindow(a.codec, window)
	if err != nil {
		return RoutingEvent{}, false, err
	}
	if !utf8.Valid(raw) {
		return RoutingEvent{}, false, ErrInvalidUTF8
	}
	frag.Payload = raw
	assembled, done, err := r.Add(frag)
	if err != nil || !done {
		return RoutingEvent{}, false, err
	}
	ev, err := ParseRouting(assembled)
	if err != nil {
		return RoutingEvent{}, false, err
	}
	return ev, true, nil
}

// Analyze implements channels.Analyze for Channel 1 (Routing). It rejects
// non-routing domains, empty inputs, invalid UTF-8, non-object/malformed JSON
// (such as plain dialogue text), and non-observation attempts.
func (a *RoutingAdapter) Analyze(ctx context.Context, f channels.Frame) ([]uint32, error) {
	if a == nil || a.codec == nil {
		return nil, ErrNilCodec
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if f.Domain != channels.Routing {
		return nil, fmt.Errorf("%w: expected domain %d (routing), got %d", ErrWrongDomain, channels.Routing, f.Domain)
	}
	return a.EncodeRaw(f.Data)
}
