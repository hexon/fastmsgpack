// Package fastmsgpack is a msgpack decoder. See the README.
package fastmsgpack

import (
	"strconv"
	"strings"

	"github.com/Jille/genericz/slicez"
	"github.com/hexon/fastmsgpack/internal"
)

// Decode the given data (with the optional given dictionary).
// Any []byte and string in the return value might point into memory from the given data. Don't modify the input data until you're done with the return value.
// The dictionary is optional and can be nil.
func Decode(data []byte, opts ...DecodeOption) (any, error) {
	var opt internal.DecodeOptions
	for _, o := range opts {
		o(&opt)
	}
	v, _, err := decodeValue(data, opt)
	return v, err
}

// NewResolver prepares a new resolver. It can be reused for multiple Resolve calls.
// You can't query the same field twice. You can't even query a child of something else you request (e.g. both "person.properties" and "person.properties.age"). This is the only reason NewResolver might return an error, which will be a ConflictingFieldsError.
// The dictionary is optional and can be nil.
func NewResolver(fields []string, opts ...DecodeOption) (*Resolver, error) {
	interests := map[string]any{}
	r := &Resolver{interests, opts, len(fields)}
	for n, f := range fields {
		if err := r.addField(f, n); err != nil {
			return nil, err
		}
	}
	return r, nil
}

type subresolver struct {
	interests   map[string]any
	destination int
	numFields   int
}

type Resolver struct {
	interests     map[string]any
	decodeOptions []DecodeOption
	numFields     int
}

// AddArrayResolver allows resolving inside array fields. For example like this pseudocode: `r.AddArrayResolve("person.addresses", NewResolver(["street"]))`.
// It returns the offset in the return value from Resolve(), which will be of type [][]any.
// AddArrayResolver can not be called concurrently with itself or Resolve.
// The dict that was given to the subresolver is not used.
//
//	r, err := NewResolver([]string{"person.properties.age"}, nil)
//	sub, err := NewResolver([]string{"street", "number"}, nil)
//	addrOffset, err := r.AddArrayResolver("person.addresses", sub)
//	found, err := r.Resolve(msgpackData)
//	age := found[0] // e.g. 5
//	addresses := found[addrOffset] // e.g. [][]any{[]any{"Main Street", 1}, []any{"Second Street", 2}}
func (r *Resolver) AddArrayResolver(field string, sub *Resolver) (int, error) {
	dst := r.numFields
	if err := r.addField(field, subresolver{sub.interests, dst, sub.numFields}); err != nil {
		return -1, err
	}
	r.numFields++
	return dst, nil
}

// ConflictingFieldsError is returned by NewResolver and AddArrayResolver if a field can't be added because it overlaps with a field
// that was added before, like "a" and "a.b", or the same field twice.
type ConflictingFieldsError struct {
	// Field is the field that was being added.
	Field string
	// ConflictsWith is a field that was added before. If multiple earlier fields conflict, this is the alphabetically first one.
	ConflictsWith string
}

func (e ConflictingFieldsError) Error() string {
	if e.Field == e.ConflictsWith {
		return "fastmsgpack: conflicting fields requested: " + strconv.Quote(e.Field) + " is requested twice"
	}
	return "fastmsgpack: conflicting fields requested: " + strconv.Quote(e.Field) + " conflicts with " + strconv.Quote(e.ConflictsWith)
}

func (r *Resolver) addField(field string, what any) error {
	sp := strings.Split(field, ".")
	dst := r.interests
	for i := 0; i < len(sp)-1; i++ {
		v := dst[sp[i]]
		m, ok := v.(map[string]any)
		if !ok {
			if v != nil {
				// Something else is requested at this path, so we can't go deeper.
				return ConflictingFieldsError{field, strings.Join(sp[:i+1], ".")}
			}
			m = map[string]any{}
			dst[sp[i]] = m
		}
		dst = m
	}
	last := sp[len(sp)-1]
	if v := dst[last]; v != nil {
		return ConflictingFieldsError{field, firstFieldIn(field, v)}
	}
	dst[last] = what
	return nil
}

// firstFieldIn returns the alphabetically first field that was requested at or below prefix.
func firstFieldIn(prefix string, v any) string {
	for {
		m, ok := v.(map[string]any)
		if !ok || len(m) == 0 {
			return prefix
		}
		first := ""
		for k := range m {
			if first == "" || k < first {
				first = k
			}
		}
		prefix += "." + first
		v = m[first]
	}
}

type SubresolverDescription struct {
	Fields       []string
	Subresolvers map[string]SubresolverDescription
	Index        int
}

// Describe returns which fields and subresolvers were registered to this Resolver.
// The returned values should not be modified.
func (r *Resolver) Describe() ([]string, map[string]SubresolverDescription) {
	fields := make([]string, r.numFields)
	subs := map[string]SubresolverDescription{}
	recurseInterests(fields, subs, r.interests, "")
	fields = fields[:len(fields)-len(subs)]
	return fields, subs
}

func recurseInterests(fields []string, subs map[string]SubresolverDescription, i any, prefix string) {
	switch i := i.(type) {
	case int:
		fields[i] = prefix
	case map[string]any:
		if prefix != "" {
			prefix += "."
		}
		for k, v := range i {
			recurseInterests(fields, subs, v, prefix+k)
		}
	case subresolver:
		sd := SubresolverDescription{
			Index:        i.destination,
			Fields:       make([]string, i.numFields),
			Subresolvers: map[string]SubresolverDescription{},
		}
		recurseInterests(sd.Fields, sd.Subresolvers, i.interests, "")
		sd.Fields = sd.Fields[:len(sd.Fields)-len(sd.Subresolvers)]
		subs[prefix] = sd
	}
}

// Resolve scans through the given data and returns an array with the fields you've requested from this Resolver.
// Any []byte and string in the return value might point into memory from the given data. Don't modify the input data until you're done with the return value.
func (r *Resolver) Resolve(data []byte, opts ...DecodeOption) (foundFields []any, retErr error) {
	rc := resolveCall{
		decoder: NewDecoder(data, slicez.Concat(r.decodeOptions, opts)...),
		result:  make([]any, r.numFields),
	}
	if err := rc.recurseMap(r.interests, false); err != nil {
		return nil, err
	}
	return rc.result, nil
}

type resolveCall struct {
	decoder *Decoder
	result  []any
}

func (rc *resolveCall) recurseMap(interests map[string]any, mustSkip bool) error {
	elements, err := rc.decoder.DecodeMapLen()
	if err != nil {
		return err
	}

	sought := len(interests)
	for elements > 0 {
		elements--
		k, err := rc.decoder.DecodeString()
		if err != nil {
			if err == ErrVoid {
				if err := rc.decoder.Skip(); err != nil {
					return err
				}
				if err := rc.decoder.Skip(); err != nil {
					return err
				}
				continue
			}
			return err
		}
		switch x := interests[k].(type) {
		case int:
			rc.result[x], err = rc.decoder.DecodeValue()
			sought--
		case map[string]any:
			sought--
			err = rc.recurseMap(x, mustSkip || sought > 0)
		case subresolver:
			sought--
			err = rc.recurseArray(x, mustSkip || sought > 0)
		default:
			err = rc.decoder.Skip()
		}
		if err == ErrVoid {
			err = rc.decoder.Skip()
		}
		if err != nil {
			return err
		}
		if elements == 0 {
			break
		}
		if sought == 0 {
			if mustSkip {
				return rc.decoder.Break()
			}
			return nil
		}
	}
	return nil
}

func (rc *resolveCall) recurseArray(sub subresolver, mustSkip bool) error {
	elements, err := rc.decoder.DecodeArrayLen()
	if err != nil {
		return err
	}
	parentResults := rc.result
	results := make([][]any, elements)
	var voided int
	for i := 0; elements > i; i++ {
		rc.result = make([]any, sub.numFields)
		if err := rc.recurseMap(sub.interests, mustSkip || i < elements-1); err != nil {
			if err == ErrVoid {
				if err := rc.decoder.Skip(); err != nil {
					return err
				}
				voided++
				continue
			}
			return err
		}
		results[i-voided] = rc.result
	}
	rc.result = parentResults
	rc.result[sub.destination] = results[:len(results)-voided]
	return nil
}
