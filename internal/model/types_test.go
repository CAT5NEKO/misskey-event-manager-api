package model

import (
	"testing"
	"time"
)

func TestTimeArrayValueMarksUnsetEntriesAsNull(t *testing.T) {
	arr := TimeArray{
		time.Time{},
		time.Date(2026, 11, 27, 0, 8, 51, 86257000, time.FixedZone("JST", 9*3600)),
	}

	got, err := arr.Value()
	if err != nil {
		t.Fatalf("Value: %v", err)
	}
	want := `{NULL,"2026-11-27T00:08:51.086257+09:00"}`
	if got != want {
		t.Fatalf("Value = %v, want %v", got, want)
	}
}

func TestTimeArrayScanPreservesUnsetEntries(t *testing.T) {
	cases := []string{
		`{"0001-01-01 00:18:59+09:18:59","2026-11-27 00:08:55.600006+09"}`,
		`{NULL,"2026-11-27 00:08:55.600006+09"}`,
	}

	for _, src := range cases {
		var arr TimeArray
		if err := arr.Scan([]byte(src)); err != nil {
			t.Fatalf("Scan(%s): %v", src, err)
		}
		if len(arr) != 2 {
			t.Fatalf("Scan(%s): len = %d, want 2", src, len(arr))
		}
		if !arr[0].IsZero() {
			t.Errorf("Scan(%s): arr[0] = %s, want zero", src, arr[0])
		}
		if arr[1].IsZero() {
			t.Errorf("Scan(%s): arr[1] must not be zero", src)
		}
		want := time.Date(2026, 11, 27, 0, 8, 55, 600006000, time.FixedZone("", 9*3600))
		if !arr[1].Equal(want) {
			t.Errorf("Scan(%s): arr[1] = %s, want %s", src, arr[1], want)
		}
	}
}

func TestTimeArrayScanQuotedNullBecomesZero(t *testing.T) {
	var arr TimeArray
	if err := arr.Scan([]byte(`{"NULL","2026-11-27 00:08:55.600006+09"}`)); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(arr) != 2 || !arr[0].IsZero() || arr[1].IsZero() {
		t.Fatalf("got %v, want [zero, nonzero]", arr)
	}
}

func TestTimeArrayScanUnsupportedTypeReturnsError(t *testing.T) {
	arr := TimeArray{time.Date(2026, 11, 27, 0, 8, 55, 0, time.UTC)}
	if err := arr.Scan(123); err == nil {
		t.Fatalf("Scan(int) returned nil error, want error")
	}
	if len(arr) != 1 || !arr[0].Equal(time.Date(2026, 11, 27, 0, 8, 55, 0, time.UTC)) {
		t.Errorf("receiver must be unchanged on unsupported type, got %v", arr)
	}
}

func TestTimeArrayRoundTrip(t *testing.T) {
	now := time.Date(2026, 11, 27, 0, 8, 51, 86257000, time.FixedZone("JST", 9*3600))
	arr := TimeArray{time.Time{}, now}

	value, err := arr.Value()
	if err != nil {
		t.Fatalf("Value: %v", err)
	}

	var got TimeArray
	if err := got.Scan(value); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(got) != len(arr) {
		t.Fatalf("len = %d, want %d", len(got), len(arr))
	}
	if !got[0].IsZero() {
		t.Errorf("got[0] = %s, want zero", got[0])
	}
	if !got[1].Equal(now) {
		t.Errorf("got[1] = %s, want %s", got[1], now)
	}
}

func TestTimeArrayScanPositionalAlignment(t *testing.T) {
	cases := []struct {
		name     string
		src      interface{}
		wantLen  int
		wantZero []bool
	}{
		{
			name:     "null then value",
			src:      []byte(`{NULL,"2026-11-27 00:08:55.600006+09"}`),
			wantLen:  2,
			wantZero: []bool{true, false},
		},
		{
			name:     "string source",
			src:      `{NULL,"2026-11-27 00:08:55.600006+09"}`,
			wantLen:  2,
			wantZero: []bool{true, false},
		},
		{
			name:     "multiple nulls keep indices",
			src:      []byte(`{NULL,"2026-11-27 00:08:55.600006+09",NULL,"2026-11-27 01:08:55+00:00"}`),
			wantLen:  4,
			wantZero: []bool{true, false, true, false},
		},
		{
			name:     "leading nulls",
			src:      []byte(`{NULL,NULL,"2026-11-27 00:08:55.600006+09"}`),
			wantLen:  3,
			wantZero: []bool{true, true, false},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var arr TimeArray
			if err := arr.Scan(tc.src); err != nil {
				t.Fatalf("Scan: %v", err)
			}
			if len(arr) != tc.wantLen {
				t.Fatalf("len = %d, want %d", len(arr), tc.wantLen)
			}
			for i, wantZero := range tc.wantZero {
				if got := arr[i].IsZero(); got != wantZero {
					t.Errorf("arr[%d].IsZero() = %v, want %v (value %s)", i, got, wantZero, arr[i])
				}
			}
		})
	}
}

func TestTimeArrayScanEmptyArray(t *testing.T) {
	for _, src := range []string{`{}`, `{ }`, ``} {
		var arr TimeArray
		if err := arr.Scan([]byte(src)); err != nil {
			t.Fatalf("Scan(%q): %v", src, err)
		}
		if len(arr) != 0 {
			t.Errorf("Scan(%q): len = %d, want 0", src, len(arr))
		}
		if arr != nil {
			t.Errorf("Scan(%q): got %v, want nil (empty collapses to nil)", src, arr)
		}
	}
}

func TestTimeArrayScanNilSource(t *testing.T) {
	arr := TimeArray{time.Date(2026, 11, 27, 0, 8, 55, 0, time.UTC)}
	if err := arr.Scan(nil); err != nil {
		t.Fatalf("Scan(nil): %v", err)
	}
	if arr != nil {
		t.Errorf("Scan(nil) = %v, want nil", arr)
	}
}

func TestTimeArrayScanSingleElement(t *testing.T) {
	var arr TimeArray
	if err := arr.Scan([]byte(`{"2026-11-27 00:08:55.600006+09"}`)); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(arr) != 1 {
		t.Fatalf("len = %d, want 1", len(arr))
	}
	if arr[0].IsZero() {
		t.Errorf("arr[0] must not be zero")
	}
	want := time.Date(2026, 11, 27, 0, 8, 55, 600006000, time.FixedZone("", 9*3600))
	if !arr[0].Equal(want) {
		t.Errorf("arr[0] = %s, want %s", arr[0], want)
	}
}

func TestTimeArrayScanTimezoneOffsets(t *testing.T) {
	cases := []struct {
		name       string
		value      string
		wantOffset int
	}{
		{"plus zero", "2026-11-27 00:08:55+00", 0},
		{"minus nine", "2026-11-27 00:08:55-09", -(9 * 3600)},
		{"plus five thirty", "2026-11-27 00:08:55+05:30", 5*3600 + 30*60},
		{"plus five thirty fifteen", "2026-11-27 00:08:55+05:30:15", 5*3600 + 30*60 + 15},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(`{"` + tc.value + `"}`)
			var arr TimeArray
			if err := arr.Scan(src); err != nil {
				t.Fatalf("Scan: %v", err)
			}
			if len(arr) != 1 {
				t.Fatalf("len = %d, want 1", len(arr))
			}
			if arr[0].IsZero() {
				t.Fatalf("parsed time is zero for %q", tc.value)
			}
			_, offset := arr[0].Zone()
			if offset != tc.wantOffset {
				t.Errorf("offset = %d, want %d", offset, tc.wantOffset)
			}
			if y, m, d := arr[0].Date(); y != 2026 || m != time.November || d != 27 {
				t.Errorf("date = %04d-%02d-%02d, want 2026-11-27", y, m, d)
			}
			if h, min, sec := arr[0].Clock(); h != 0 || min != 8 || sec != 55 {
				t.Errorf("clock = %02d:%02d:%02d, want 00:08:55", h, min, sec)
			}
		})
	}
}

func TestTimeArrayValueFormatsRFC3339Nano(t *testing.T) {
	tm := time.Date(2026, 11, 27, 0, 8, 55, 600006000, time.FixedZone("JST", 9*3600))
	arr := TimeArray{tm}

	got, err := arr.Value()
	if err != nil {
		t.Fatalf("Value: %v", err)
	}
	want := `{"2026-11-27T00:08:55.600006+09:00"}`
	if got != want {
		t.Errorf("Value = %v, want %v", got, want)
	}
}

func TestTimeArrayValueZeroTimesBecomeNull(t *testing.T) {
	tm := time.Date(2026, 11, 27, 0, 8, 55, 600006000, time.FixedZone("JST", 9*3600))
	arr := TimeArray{time.Time{}, time.Time{}, tm}

	got, err := arr.Value()
	if err != nil {
		t.Fatalf("Value: %v", err)
	}
	want := `{NULL,NULL,"2026-11-27T00:08:55.600006+09:00"}`
	if got != want {
		t.Errorf("Value = %v, want %v", got, want)
	}
}

func TestTimeArrayValueNilSlice(t *testing.T) {
	var arr TimeArray
	got, err := arr.Value()
	if err != nil {
		t.Fatalf("Value: %v", err)
	}
	if got != "{}" {
		t.Errorf("Value = %v, want {}", got)
	}
}

func TestTimeArrayRoundTripPreservesValuesAndZeroPositions(t *testing.T) {
	jst := time.FixedZone("JST", 9*3600)
	cases := []struct {
		name string
		in   TimeArray
	}{
		{
			name: "zeros and values",
			in: TimeArray{
				time.Time{},
				time.Date(2026, 11, 27, 0, 8, 55, 600006000, jst),
				time.Time{},
				time.Date(2026, 11, 28, 12, 34, 56, 0, time.UTC),
			},
		},
		{
			name: "all zeros",
			in:   TimeArray{time.Time{}, time.Time{}},
		},
		{
			name: "empty",
			in:   TimeArray{},
		},
		{
			name: "nil",
			in:   nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value, err := tc.in.Value()
			if err != nil {
				t.Fatalf("Value: %v", err)
			}
			var got TimeArray
			if err := got.Scan(value); err != nil {
				t.Fatalf("Scan: %v", err)
			}
			if len(got) != len(tc.in) {
				t.Fatalf("len = %d, want %d", len(got), len(tc.in))
			}
			if len(tc.in) == 0 && got != nil {
				t.Fatalf("got = %v, want nil", got)
			}
			for i := range tc.in {
				if tc.in[i].IsZero() {
					if !got[i].IsZero() {
						t.Errorf("got[%d] = %s, want zero", i, got[i])
					}
					continue
				}
				if got[i].IsZero() {
					t.Errorf("got[%d] is zero, want %s", i, tc.in[i])
					continue
				}
				if !got[i].Equal(tc.in[i]) {
					t.Errorf("got[%d] = %s, want %s", i, got[i], tc.in[i])
				}
			}
		})
	}
}

func TestTimeArrayScanParseFailureReturnsError(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "single invalid element",
			src:  `{"not-a-time"}`,
		},
		{
			name: "invalid after valid",
			src:  `{"2026-11-27 00:08:55.600006+09","not-a-time"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			known := time.Date(2026, 11, 27, 0, 8, 55, 600006000, time.FixedZone("JST", 9*3600))
			arr := TimeArray{known}
			before := make(TimeArray, len(arr))
			copy(before, arr)

			err := arr.Scan([]byte(tc.src))
			if err == nil {
				t.Fatalf("Scan(%q) returned nil error, want error", tc.src)
			}
			if len(arr) != len(before) {
				t.Fatalf("receiver len = %d, want unchanged %d", len(arr), len(before))
			}
			for i := range before {
				if !arr[i].Equal(before[i]) {
					t.Errorf("receiver[%d] = %s, want unchanged %s", i, arr[i], before[i])
				}
			}
		})
	}
}

func TestTimeArrayScanEmptyElementsBecomeZero(t *testing.T) {
	src := `{"2026-11-27 00:08:55.600006+09",,}`

	var arr TimeArray
	if err := arr.Scan([]byte(src)); err != nil {
		t.Fatalf("Scan(%q): %v", src, err)
	}
	if len(arr) != 3 {
		t.Fatalf("len = %d, want 3", len(arr))
	}
	wantZero := []bool{false, true, true}
	for i, want := range wantZero {
		if got := arr[i].IsZero(); got != want {
			t.Errorf("arr[%d].IsZero() = %v, want %v", i, got, want)
		}
	}
}
