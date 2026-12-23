package spec

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
)

// SHA256Hex returns the lowercase 64-character hex SHA-256 digest of raw.
func SHA256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type validator interface {
	Validate() error
}

type canonicalNormalizer interface {
	normalizedAny() any
}

func validateAny(v any) (reflect.Value, any, error) {
	if v == nil {
		return reflect.Value{}, nil, fmt.Errorf("%w: nil value", ErrInvalidContract)
	}
	rv := reflect.ValueOf(v)
	deepestNonNil := v
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return reflect.Value{}, nil, fmt.Errorf("%w: nil pointer", ErrInvalidContract)
		}
		deepestNonNil = rv.Interface()
		rv = rv.Elem()
	}
	if val, ok := deepestNonNil.(validator); ok {
		if err := val.Validate(); err != nil {
			return reflect.Value{}, nil, err
		}
	} else if val, ok := rv.Interface().(validator); ok {
		if err := val.Validate(); err != nil {
			return reflect.Value{}, nil, err
		}
	}
	return rv, deepestNonNil, nil
}

// CanonicalJSON validates v (when it implements Validate() error) and returns
// deterministic, compact JSON with lexicographically sorted object keys and
// unescaped HTML characters.
func CanonicalJSON(v any) ([]byte, error) {
	rv, deepestNonNil, err := validateAny(v)
	if err != nil {
		return nil, err
	}
	target := rv.Interface()
	if norm, ok := target.(canonicalNormalizer); ok {
		target = norm.normalizedAny()
	} else if norm, ok := deepestNonNil.(canonicalNormalizer); ok {
		target = norm.normalizedAny()
	}
	raw, err := json.Marshal(target)
	if err != nil {
		return nil, err
	}
	parsed, err := parseStrictJSON(raw, false)
	if err != nil {
		return nil, err
	}
	return encodeSortedJSON(parsed)
}

// CanonicalDigest validates v, serializes it via CanonicalJSON, and returns its
// lowercase 64-character SHA-256 digest.
func CanonicalDigest(v any) (string, error) {
	raw, err := CanonicalJSON(v)
	if err != nil {
		return "", err
	}
	return SHA256Hex(raw), nil
}

// DecodeCanonical strictly decodes raw canonical JSON bytes into dst, rejecting
// oversized inputs, duplicate keys, unknown fields, noncanonical formatting or
// key ordering, trailing tokens, and validation errors.
func DecodeCanonical(raw []byte, dst any) error {
	return decodeJSON(raw, dst, true)
}

// DecodeValidated strictly decodes raw JSON bytes (allowing indentation) into
// dst, rejecting oversized inputs, duplicate keys, unknown fields, trailing
// tokens, and validation errors.
func DecodeValidated(raw []byte, dst any) error {
	return decodeJSON(raw, dst, false)
}

func decodeJSON(raw []byte, dst any, requireCanonical bool) error {
	rv := reflect.ValueOf(dst)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fmt.Errorf("%w: destination must be a non-nil pointer", ErrInvalidContract)
	}
	if len(raw) == 0 {
		return fmt.Errorf("%w: empty payload", ErrNonCanonical)
	}
	if len(raw) > MaxContractBytes {
		return fmt.Errorf("%w: payload %d exceeds %d bytes", ErrBudgetExceeded, len(raw), MaxContractBytes)
	}
	parsed, err := parseStrictJSON(raw, true)
	if err != nil {
		return err
	}
	if parsed == nil {
		return fmt.Errorf("%w: null JSON payload", ErrInvalidContract)
	}
	if requireCanonical {
		canonical, err := encodeSortedJSON(parsed)
		if err != nil {
			return err
		}
		if !bytes.Equal(canonical, raw) {
			return fmt.Errorf("%w: byte representation differs from canonical JSON", ErrNonCanonical)
		}
	}

	rv.Elem().SetZero()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContract, err)
	}
	if err := checkTrailingEOF(dec); err != nil {
		return err
	}
	if _, _, err := validateAny(dst); err != nil {
		return err
	}
	if requireCanonical {
		reEncoded, err := CanonicalJSON(dst)
		if err != nil {
			return err
		}
		if !bytes.Equal(reEncoded, raw) {
			return fmt.Errorf("%w: re-encoded canonical JSON differs", ErrNonCanonical)
		}
	}
	return nil
}

func parseStrictJSON(raw []byte, checkTrailing bool) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	val, err := decodeStrictValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if checkTrailing {
		if err := checkTrailingEOF(dec); err != nil {
			return nil, err
		}
	}
	return val, nil
}

const maxJSONDepth = 32

func decodeStrictValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxJSONDepth {
		return nil, fmt.Errorf("%w: JSON nesting depth exceeds %d", ErrInvalidContract, maxJSONDepth)
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNonCanonical, err)
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		obj := make(map[string]any)
		for dec.More() {
			kTok, err := dec.Token()
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrNonCanonical, err)
			}
			key, ok := kTok.(string)
			if !ok {
				return nil, fmt.Errorf("%w: non-string object key", ErrNonCanonical)
			}
			if _, exists := obj[key]; exists {
				return nil, fmt.Errorf("%w: %q", ErrDuplicateKey, key)
			}
			val, err := decodeStrictValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			obj[key] = val
		}
		endTok, err := dec.Token()
		if err != nil || endTok != json.Delim('}') {
			return nil, fmt.Errorf("%w: expected closing brace", ErrNonCanonical)
		}
		return obj, nil
	case '[':
		arr := make([]any, 0)
		for dec.More() {
			val, err := decodeStrictValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		endTok, err := dec.Token()
		if err != nil || endTok != json.Delim(']') {
			return nil, fmt.Errorf("%w: expected closing bracket", ErrNonCanonical)
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("%w: unexpected delimiter %q", ErrNonCanonical, delim)
	}
}

func checkTrailingEOF(dec *json.Decoder) error {
	tok, err := dec.Token()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: trailing token error: %v", ErrNonCanonical, err)
	}
	return fmt.Errorf("%w: unexpected trailing token %v", ErrNonCanonical, tok)
}

func encodeSortedJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	out := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	return out, nil
}

// containsHiddenMarker checks whether s contains any hidden-cause or
// evaluator-secret marker that must never appear in worker-visible labels.
func containsHiddenMarker(s string) bool {
	lower := strings.ToLower(s)
	for _, marker := range []string{
		"hidden_cause",
		"common_cause",
		"fault_truth",
		"answer_key",
		"ground_truth",
		"sealed_key",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
