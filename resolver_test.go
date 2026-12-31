package fastmsgpack

import (
	"errors"
	"testing"
)

func TestResolverConflicts(t *testing.T) {
	tests := []struct {
		name          string
		fields        []string
		arrays        []string
		wantErr       bool
		conflictsWith string
		wantMsg       string
	}{
		{name: "distinct", fields: []string{"a.b", "a.c", "d"}, arrays: []string{"a.e"}},
		{name: "twice", fields: []string{"a.b", "a.b"}, wantErr: true, conflictsWith: "a.b",
			wantMsg: `fastmsgpack: conflicting fields requested: "a.b" is requested twice`},
		{name: "child of field", fields: []string{"a", "a.b.c"}, wantErr: true, conflictsWith: "a",
			wantMsg: `fastmsgpack: conflicting fields requested: "a.b.c" conflicts with "a"`},
		{name: "parent of fields", fields: []string{"a.y.z", "a.x", "a"}, wantErr: true, conflictsWith: "a.x"},
		{name: "child of array", fields: []string{"a.b"}, arrays: []string{"a"}, wantErr: true, conflictsWith: "a.b"},
		{name: "array inside field", fields: []string{"a"}, arrays: []string{"a.b"}, wantErr: true, conflictsWith: "a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, err := NewResolver(tc.fields)
			if err == nil {
				sub, _ := NewResolver([]string{"x"})
				for _, a := range tc.arrays {
					if _, err = r.AddArrayResolver(a, sub); err != nil {
						break
					}
				}
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("got error %v, want error: %v", err, tc.wantErr)
			}
			if err == nil {
				return
			}
			var cfe ConflictingFieldsError
			if !errors.As(err, &cfe) {
				t.Fatalf("got %T, want ConflictingFieldsError", err)
			}
			if cfe.ConflictsWith != tc.conflictsWith {
				t.Errorf("ConflictsWith = %q, want %q", cfe.ConflictsWith, tc.conflictsWith)
			}
			if tc.wantMsg != "" && err.Error() != tc.wantMsg {
				t.Errorf("Error() = %q, want %q", err.Error(), tc.wantMsg)
			}
		})
	}
}
