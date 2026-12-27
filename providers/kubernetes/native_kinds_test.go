// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"reflect"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
)

func TestNativeKindsMatchScheme(t *testing.T) {
	want := map[schema.GroupVersion][]string{}
	for gvk, typ := range scheme.Scheme.AllKnownTypes() {
		gv := gvk.GroupVersion()
		// Discovery documents such as APIGroupList also have registered pairs,
		// but their items have no ObjectMeta and are not resource collections.
		if isNativeAPIGroup(gv.Group) && scheme.Scheme.Recognizes(gv.WithKind(gvk.Kind+"List")) &&
			reflect.PointerTo(typ).Implements(reflect.TypeFor[metav1.Object]()) {
			want[gv] = append(want[gv], gvk.Kind)
		}
	}
	for gv, kinds := range want {
		slices.Sort(kinds)
		if !slices.Equal(nativeKinds[gv], kinds) {
			t.Errorf("want {Group: %q, Version: %q}: %#v", gv.Group, gv.Version, kinds)
		}
	}
	for gv := range nativeKinds {
		if want[gv] == nil {
			t.Errorf("client-go no longer has %s", gv)
		}
	}
}
