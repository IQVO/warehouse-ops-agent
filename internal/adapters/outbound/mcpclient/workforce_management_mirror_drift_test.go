package mcpclient

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// workforce-management publishes no input or output schema of get_staffing_gap
// (its registry golden is a TSV of names and hints), so nothing pins the shape
// of that tool: the stand-in structs in workforce_management_test.go are
// MIRRORED by hand from the producer's tools.go (staffingGapInput) and
// mapping.go (staffingGap). This file is the drift check for that mirror: the
// comparison below runs on fixtures in `make test`, and the live comparison
// against the producer's develop is opt-in (PIN_DRIFT=1, needs gh) and runs in
// the weekly drift job, like the capability-graph pin. A producer that gains,
// loses or re-tags a property fails that job, which is the trigger to refresh
// the mirror (and to decide whether the staffing port may send the new key).

const (
	producerRepo       = "IQVO/workforce-management"
	producerToolsPath  = "internal/adapters/inbound/mcp/tools.go"
	producerMappingGo  = "internal/adapters/inbound/mcp/mapping.go"
	producerInputName  = "staffingGapInput"
	producerOutputName = "staffingGap"
)

// field is one exported struct member as it appears on the wire.
type field struct {
	Name      string // Go field name
	JSON      string // json key
	OmitEmpty bool
	Type      string
}

func (f field) String() string {
	opt := "required"
	if f.OmitEmpty {
		opt = "optional"
	}
	return fmt.Sprintf("%s %s json:%q (%s)", f.Name, f.Type, f.JSON, opt)
}

// producerShape parses Go source and returns the wire shape of the named struct.
func producerShape(src []byte, structName string) ([]field, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "producer.go", src, 0)
	if err != nil {
		return nil, err
	}
	var out []field
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != structName {
			return true
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			return true
		}
		found = true
		for _, f := range st.Fields.List {
			out = append(out, astFields(f)...)
		}
		return false
	})
	if !found {
		return nil, fmt.Errorf("struct %s not found in the producer source", structName)
	}
	return out, nil
}

func astFields(f *ast.Field) []field {
	typ := types(f.Type)
	var tag string
	if f.Tag != nil {
		tag = strings.Trim(f.Tag.Value, "`")
	}
	var out []field
	for _, name := range f.Names {
		out = append(out, wireField(name.Name, typ, tag))
	}
	return out
}

func types(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + types(t.X)
	case *ast.ArrayType:
		return "[]" + types(t.Elt)
	default:
		return fmt.Sprintf("%T", e)
	}
}

func wireField(name, typ, rawTag string) field {
	key, omit := jsonTag(reflect.StructTag(rawTag).Get("json"), name)
	return field{Name: name, JSON: key, OmitEmpty: omit, Type: typ}
}

func jsonTag(tag, goName string) (key string, omitEmpty bool) {
	parts := strings.Split(tag, ",")
	key = parts[0]
	if key == "" {
		key = goName
	}
	for _, p := range parts[1:] {
		if p == "omitempty" {
			omitEmpty = true
		}
	}
	return key, omitEmpty
}

// mirrorShape reads the same shape from a mirror struct by reflection.
func mirrorShape(v any) []field {
	rt := reflect.TypeOf(v)
	out := make([]field, 0, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		out = append(out, wireField(sf.Name, sf.Type.String(), string(sf.Tag)))
	}
	return out
}

// shapeDiff names every difference between the mirror and the producer, by json
// key: a property one side lacks, a different optionality, or a different type.
func shapeDiff(mirror, producer []field) []string {
	byKey := func(fs []field) map[string]field {
		m := make(map[string]field, len(fs))
		for _, f := range fs {
			m[f.JSON] = f
		}
		return m
	}
	m, p := byKey(mirror), byKey(producer)
	var diffs []string
	for k, pf := range p {
		mf, ok := m[k]
		switch {
		case !ok:
			diffs = append(diffs, "producer has "+pf.String()+", the mirror lacks it")
		case mf.OmitEmpty != pf.OmitEmpty || mf.Type != pf.Type:
			diffs = append(diffs, "mirror has "+mf.String()+", producer has "+pf.String())
		}
	}
	for k, mf := range m {
		if _, ok := p[k]; !ok {
			diffs = append(diffs, "mirror has "+mf.String()+", the producer lacks it")
		}
	}
	sort.Strings(diffs)
	return diffs
}

// --- the comparison on fixtures (always runs) -----------------------------------

const producerFixture = `package mcp

type staffingGapInput struct {
	SiteCode   string ` + "`json:\"siteCode,omitempty\" jsonschema:\"x\"`" + `
	BuildingId string ` + "`json:\"buildingId,omitempty\"`" + `
	ShiftId    string ` + "`json:\"shiftId\"`" + `
	PathId     string ` + "`json:\"pathId\"`" + `
}

type staffingGap struct {
	ShiftId      string ` + "`json:\"shiftId\"`" + `
	PlannedHeads int    ` + "`json:\"plannedHeads\"`" + `
}
`

func fixtureMirror() []field {
	return []field{
		{"SiteCode", "siteCode", true, "string"}, {"BuildingId", "buildingId", true, "string"},
		{"ShiftId", "shiftId", false, "string"}, {"PathId", "pathId", false, "string"},
	}
}

func TestMirrorDrift_ParsesTheProducerStructAndFindsNoDifference(t *testing.T) {
	got, err := producerShape([]byte(producerFixture), "staffingGapInput")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0] != (field{"SiteCode", "siteCode", true, "string"}) {
		t.Fatalf("parsed shape = %v", got)
	}
	if d := shapeDiff(fixtureMirror(), got); len(d) != 0 {
		t.Fatalf("identical shapes differ: %v", d)
	}
	if _, err := producerShape([]byte(producerFixture), "nope"); err == nil {
		t.Fatal("a missing struct must be an error, not an empty shape")
	}
}

func TestMirrorDrift_NamesEachKindOfProducerChange(t *testing.T) {
	producer, _ := producerShape([]byte(producerFixture), "staffingGapInput")
	cases := map[string]struct {
		mutate func([]field) []field
		want   string
	}{
		"producer gains a property": {func(m []field) []field { return m[:3] }, "producer has PathId string"},
		"producer loses a property": {func(m []field) []field {
			return append(m, field{"ScheduledShiftId", "scheduledShiftId", true, "string"})
		}, "the producer lacks it"},
		"optionality changes": {func(m []field) []field { m[2].OmitEmpty = true; return m }, "mirror has ShiftId string json:\"shiftId\" (optional)"},
		"type changes":        {func(m []field) []field { m[3].Type = "int"; return m }, "mirror has PathId int"},
		"key is renamed":      {func(m []field) []field { m[3].JSON = "path"; return m }, "the mirror lacks it"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			d := shapeDiff(c.mutate(fixtureMirror()), producer)
			if len(d) == 0 || !strings.Contains(strings.Join(d, "\n"), c.want) {
				t.Fatalf("diff = %v, want one containing %q", d, c.want)
			}
		})
	}
}

func TestMirrorDrift_ReadsTheMirrorStructsByReflection(t *testing.T) {
	got := mirrorShape(staffingGapInput{})
	want := []field{
		{"SiteCode", "siteCode", true, "string"}, {"BuildingId", "buildingId", true, "string"},
		{"ShiftId", "shiftId", false, "string"}, {"PathId", "pathId", false, "string"},
	}
	if d := shapeDiff(got, want); len(d) != 0 || len(got) != len(want) {
		t.Fatalf("mirror shape = %v (%v)", got, d)
	}
}

// --- the live comparison (weekly drift job only) --------------------------------

func producerSource(t *testing.T, path string) []byte {
	t.Helper()
	out, err := exec.Command("gh", "api", "repos/"+producerRepo+"/contents/"+path+"?ref=develop",
		"-H", "Accept: application/vnd.github.raw").Output()
	if err != nil {
		t.Fatalf("reading %s %s on develop: %v", producerRepo, path, err)
	}
	return out
}

// TestWorkforceManagementMirror_IsCurrent compares the hand mirror of
// get_staffing_gap's input and output with workforce-management's develop.
// Opt-in (PIN_DRIFT=1, needs gh): a plain `make test` never touches the network.
func TestWorkforceManagementMirror_IsCurrent(t *testing.T) {
	if os.Getenv("PIN_DRIFT") != "1" {
		t.Skip("PIN_DRIFT=1 runs the live comparison against workforce-management develop")
	}
	for _, c := range []struct {
		what, path, name string
		mirror           any
	}{
		{"get_staffing_gap input", producerToolsPath, producerInputName, staffingGapInput{}},
		{"get_staffing_gap output", producerMappingGo, producerOutputName, staffingGapOutput{}},
	} {
		producer, err := producerShape(producerSource(t, c.path), c.name)
		if err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		if d := shapeDiff(mirrorShape(c.mirror), producer); len(d) != 0 {
			t.Errorf("%s drifted from %s develop (refresh the mirror in workforce_management_test.go, then decide whether the staffing port may send a new key): %s",
				c.what, producerRepo, strings.Join(d, "; "))
		}
	}
}
