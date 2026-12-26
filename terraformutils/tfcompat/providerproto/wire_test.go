// SPDX-License-Identifier: Apache-2.0

package providerproto

import (
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin5"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin6"
	"google.golang.org/protobuf/proto"
)

// Encode the provider's side independently of the reduced client descriptors.
// Both full protocols include server_capabilities (schema response field 6)
// and deferred (read response field 4), which the client does not declare.
func TestFullProviderResponses(t *testing.T) {
	schema := []byte("\x32\x02\x08\x01" + // server_capabilities
		"\x22\x0a\x08\x01\x12\x06denied" + // error diagnostic
		"\x0a\x02\x08\x07") // provider schema version 7
	read := []byte("\x1a\x03abc" + // private
		"\x22\x02\x08\x01" + // deferred
		"\x2a\x06\x0a\x04\x12\x02{}" + // identity JSON
		"\x12\x0a\x08\x01\x12\x06denied") // error diagnostic
	var s5 tfplugin5.GetProviderSchema_Response
	var s6 tfplugin6.GetProviderSchema_Response
	var r5 tfplugin5.ReadResource_Response
	var r6 tfplugin6.ReadResource_Response
	for _, msg := range []proto.Message{&s5, &s6} {
		if err := proto.Unmarshal(schema, msg); err != nil {
			t.Fatalf("%T: %v", msg, err)
		}
	}
	for _, msg := range []proto.Message{&r5, &r6} {
		if err := proto.Unmarshal(read, msg); err != nil {
			t.Fatalf("%T: %v", msg, err)
		}
	}
	if s5.GetProvider().GetVersion() != 7 || s6.GetProvider().GetVersion() != 7 {
		t.Error("provider schema lost after capabilities")
	}
	if len(s5.Diagnostics) != 1 || len(s6.Diagnostics) != 1 || len(r5.Diagnostics) != 1 || len(r6.Diagnostics) != 1 {
		t.Fatal("missing diagnostics")
	}
	if s5.Diagnostics[0].Severity != tfplugin5.Diagnostic_ERROR || s6.Diagnostics[0].Severity != tfplugin6.Diagnostic_ERROR ||
		r5.Diagnostics[0].Summary != "denied" || r6.Diagnostics[0].Summary != "denied" {
		t.Error("provider error lost")
	}
	if string(r5.Private) != "abc" || string(r6.Private) != "abc" ||
		string(r5.GetNewIdentity().GetIdentityData().GetJson()) != "{}" || string(r6.GetNewIdentity().GetIdentityData().GetJson()) != "{}" {
		t.Error("read response lost private state or identity")
	}
}
