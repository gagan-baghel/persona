package extension

import (
	"reflect"
	"strings"
	"testing"
)

// An extension never gets more than the user granted (P10): an upgrade asking for any permission the installed grant
// lacks is shown to the user first (MorePermissions). The comparisons name each field by hand, so these walk the
// permission structs by reflection: every field, a new one included, must tell a grant without it from one with it.

// grantField is one leaf of a permission struct (a field that is not itself a struct or a pointer to one), named by its
// path from the struct ("Storage.Queues"), with the field indexes that reach it.
type grantField struct {
	path  string
	steps []int
}

// grantFields are the leaves of the struct type t.
func grantFields(t reflect.Type, prefix string, steps []int) []grantField {
	var out []grantField
	for i := range t.NumField() {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue // not in a manifest: nothing can ask for it
		}
		path, at := prefix+sf.Name, append(append([]int(nil), steps...), i)
		ft := sf.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct {
			out = append(out, grantFields(ft, path+".", at)...)
			continue
		}
		out = append(out, grantField{path: path, steps: at})
	}
	return out
}

// leaf is f's field in the struct ptr points to, with the structs on the way there made (a nil pointer becomes an
// empty struct), so a grant of f's parent is there on both sides of a comparison.
func (f grantField) leaf(ptr any) reflect.Value {
	v := reflect.ValueOf(ptr).Elem()
	for i, step := range f.steps {
		v = v.Field(step)
		if i == len(f.steps)-1 {
			break
		}
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
	}
	return v
}

// grantSample is what a case asks for in a list field whose comparison reads only well-formed values (an HTTPS origin,
// a storage key or prefix). Any other field asks for more by its kind (askMore).
var grantSample = map[string][]string{
	"Browser.Sites":    {"https://example.com"},
	"Storage.Keys":     {"state/check"},
	"Storage.Patterns": {"state/check/*"},
}

// askMore sets f in the struct ptr points to one step past what it holds: true, one more list entry, a number up.
func (f grantField) askMore(t *testing.T, ptr any) {
	t.Helper()
	v := f.leaf(ptr)
	switch {
	case v.Kind() == reflect.Bool:
		v.SetBool(true)
	case v.Kind() == reflect.String:
		v.SetString(v.String() + "persona-check")
	case v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.String:
		add := grantSample[f.path]
		if add == nil {
			add = []string{"persona-check"}
		}
		for _, s := range add {
			v.Set(reflect.Append(v, reflect.ValueOf(s).Convert(v.Type().Elem())))
		}
	case v.CanInt():
		v.SetInt(v.Int() + 1)
	case v.CanUint():
		v.SetUint(v.Uint() + 1)
	default:
		t.Fatalf("%s is a %s: teach askMore (perm_fields_test.go) to ask for more of it", f.path, v.Type())
	}
}

// grantContexts are the grants each case starts from, on both sides of the comparison: nothing, and the browser.run
// scope, next to which alone the browser sites mean something (browserCovers). Fresh values each call.
func grantContexts() []Permissions {
	return []Permissions{{}, {Hub: []string{ScopeBrowserRun}}}
}

// Every field of Permissions is compared: for each one there is a grant that covers itself and does not cover the same
// grant asking for more of that field alone, so an upgrade adding it asks the user (MorePermissions). A field added to
// Permissions without a comparison fails here by name.
func TestCoversComparesEveryPermissionField(t *testing.T) {
	fields := grantFields(reflect.TypeFor[Permissions](), "", nil)
	if len(fields) < reflect.TypeFor[Permissions]().NumField() {
		t.Fatalf("found %d fields in Permissions, fewer than its %d top-level ones", len(fields), reflect.TypeFor[Permissions]().NumField())
	}
	for _, f := range fields {
		told := false
		for i := range grantContexts() {
			granted, asked := grantContexts()[i], grantContexts()[i]
			f.leaf(&granted)
			f.askMore(t, &asked)
			if !granted.Covers(granted) || granted.Covers(asked) {
				continue
			}
			installed := &Extension{Record: Record{Granted: granted}, Full: &Manifest{Permissions: granted}}
			if MorePermissions(installed, &Manifest{Permissions: granted}) {
				t.Errorf("Permissions.%s: upgrading to the very grant installed asks the user again", f.path)
			}
			if !MorePermissions(installed, &Manifest{Permissions: asked}) {
				t.Errorf("Permissions.%s: Covers tells the grants apart but MorePermissions does not ask the user", f.path)
			}
			told = true
			break
		}
		if !told {
			where := "Permissions.Covers (server/internal/extension/perm.go)"
			if parent, _, nested := strings.Cut(f.path, "."); nested {
				where += " or the comparison of " + parent + " it calls"
			}
			t.Errorf("Permissions.%s: a grant without it covers one asking for it, so an upgrade adding it installs "+
				"without asking the user. Compare it in %s; if it means something only next to another grant, add that "+
				"grant to grantContexts (perm_fields_test.go)", f.path, where)
		}
	}
}

// Every field of NodePermissions (what a node program asks for on the user's computers) asks again: a node program
// upgraded to ask for more of one field alone has a new consent line (NodeAdds, MorePermissions).
func TestNodeAddsAsksForEveryNodePermissionField(t *testing.T) {
	for _, f := range grantFields(reflect.TypeFor[NodePermissions](), "", nil) {
		var granted, asked NodePermissions
		f.leaf(&granted)
		f.askMore(t, &asked)
		was := &Manifest{Node: &NodeRuntime{Permissions: granted}}
		same := &Manifest{Node: &NodeRuntime{Permissions: granted}}
		more := &Manifest{Node: &NodeRuntime{Permissions: asked}}
		if NodeAdds(was, same) {
			t.Errorf("NodePermissions.%s: upgrading to the very node grant installed asks the user again", f.path)
		}
		if !NodeAdds(was, more) {
			t.Errorf("NodePermissions.%s: a node program upgraded to ask for it shows no new consent line, so the "+
				"upgrade installs without asking the user. Add its line to nodeLines (server/internal/extension/perm.go)", f.path)
			continue
		}
		if !MorePermissions(&Extension{Full: was}, more) {
			t.Errorf("NodePermissions.%s: NodeAdds asks for it but MorePermissions does not ask the user", f.path)
		}
	}
}
