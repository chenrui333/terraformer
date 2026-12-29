//go:build !windows

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providertest"
	"github.com/spf13/cobra"
	"github.com/zclconf/go-cty/cty"
)

// The test binary also acts as the CLI and as its provider plugin, so the
// canaries take the same path as real credentials: discovery, plugin, state,
// configuration, plans, reports and logs.
const (
	canaryCLI  = "TERRAFORMER_CANARY_CLI"
	canaryMode = "TERRAFORMER_CANARY_MODE"
)

func TestMain(m *testing.M) {
	switch {
	case os.Getenv("TF_PLUGIN_MAGIC_COOKIE") != "":
		serveCanaryPlugin()
	case os.Getenv(canaryCLI) != "":
		registerProvider("canary", newCanaryCommand, func() terraformutils.ProviderGenerator { return &canaryProvider{} })
		code, err := ExitStatus(Execute())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(code)
	default:
		os.Exit(m.Run())
	}
}

// secret returns a synthetic credential that names the place it was put in.
func secret(place string) string { return "canary0" + place + "0value" }

var canaryPlaces = []string{
	"argument", "computed", "configure", "discovery", "header", "id", "map", "nested", "payload",
	"plan", "property", "read", "report", "stderr", "token", "url", "securestring",
}

const (
	ordinary = "ordinary-setting"
	unlisted = "unlisted-value" // marked by the provider, but without a decision
)

type canaryRow struct {
	service, kind, id string
	block             *configschema.Block
	state             map[string]cty.Value
	skipped           bool
}

func canaryRows() []canaryRow {
	text := func(edit func(*configschema.Attribute)) *configschema.Attribute {
		attr := &configschema.Attribute{Type: cty.String, Optional: true}
		if edit != nil {
			edit(attr)
		}
		return attr
	}
	sensitive := func(a *configschema.Attribute) { a.Sensitive = true }
	computed := func(a *configschema.Attribute) { a.Optional, a.Computed, a.Sensitive = false, true, true }
	texts := func(a *configschema.Attribute) { a.Type = cty.Map(cty.String) }
	type attributes = map[string]*configschema.Attribute
	block := func(attrs attributes, nested map[string]attributes) *configschema.Block {
		b := &configschema.Block{Attributes: attributes{}, BlockTypes: map[string]*configschema.NestedBlock{}}
		maps.Copy(b.Attributes, attrs)
		b.Attributes["id"] = &configschema.Attribute{Type: cty.String, Computed: true}
		b.Attributes["name"] = text(nil)
		for name, attrs := range nested {
			b.BlockTypes[name] = &configschema.NestedBlock{Block: configschema.Block{Attributes: attrs}, Nesting: configschema.NestingList}
		}
		return b
	}
	list := func(fields map[string]cty.Value) cty.Value { return cty.ListVal([]cty.Value{cty.ObjectVal(fields)}) }
	one := func(key, value string) cty.Value { return cty.MapVal(map[string]cty.Value{key: cty.StringVal(value)}) }
	parameter := block(attributes{"type": text(nil), "value": text(sensitive)}, nil)
	project := block(nil, map[string]attributes{"environments": {"key": text(nil), "api_key": text(computed)}})
	project.BlockTypes["environments"].Nesting = configschema.NestingMap
	return []canaryRow{
		{"kept", "canary_plain", "plain", block(attributes{"unlisted": text(computed)}, nil), map[string]cty.Value{"unlisted": cty.StringVal(unlisted)}, false},
		{"kept", "aws_ssm_parameter", "string", parameter, map[string]cty.Value{"type": cty.StringVal("String"), "value": cty.StringVal(ordinary)}, false},
		{"kept", "heroku_addon", "addon", block(attributes{"config_var_values": text(func(a *configschema.Attribute) { computed(a); texts(a) })}, nil),
			map[string]cty.Value{"config_var_values": one("KEY", secret("map"))}, false},
		{"kept", "azurerm_storage_account", "account", block(attributes{"primary_access_key": text(computed)}, nil), map[string]cty.Value{"primary_access_key": cty.StringVal(secret("computed"))}, false},
		{"kept", "keycloak_openid_client", "client", block(attributes{"client_secret": text(sensitive)}, nil), map[string]cty.Value{"client_secret": cty.StringVal(secret("argument"))}, false},
		{"kept", "launchdarkly_project", "project", project,
			map[string]cty.Value{"environments": cty.MapVal(map[string]cty.Value{"production": cty.ObjectVal(map[string]cty.Value{
				"key": cty.StringVal("production"), "api_key": cty.StringVal(secret("nested"))})})}, false},
		{"skipped", "canary_plain", "other", nil, nil, false},
		{"skipped", "aws_ssm_parameter", "secure", parameter, map[string]cty.Value{"type": cty.StringVal("SecureString"), "value": cty.StringVal(secret("securestring"))}, true},
		{"skipped", "aws_appsync_api_key", secret("id"), block(nil, nil), nil, true},
		{"skipped", "aws_glue_connection", "glue", block(attributes{"connection_properties": text(func(a *configschema.Attribute) { sensitive(a); texts(a) })}, nil),
			map[string]cty.Value{"connection_properties": one("JDBC_CONNECTION_URL", "jdbc:sqlserver://db;user=app;pwd="+secret("property"))}, true},
		{"skipped", "kubernetes_secret_v1", "apps/login", block(attributes{"data": text(func(a *configschema.Attribute) { sensitive(a); texts(a) })}, nil),
			map[string]cty.Value{"data": one("password", secret("payload"))}, true},
		{"skipped", "logzio_endpoint", "slack", block(nil, map[string]attributes{"slack": {"url": text(nil)}}),
			map[string]cty.Value{"slack": list(map[string]cty.Value{"url": cty.StringVal("https://hooks.slack.com/services/" + secret("url"))})}, true},
		{"skipped", "mackerel_monitor", "monitor", block(nil, map[string]attributes{"external": {"headers": text(texts)}}),
			map[string]cty.Value{"external": list(map[string]cty.Value{"headers": one("Authorization", "Bearer "+secret("header"))})}, true},
	}
}

func serveCanaryPlugin() {
	fmt.Fprintln(os.Stderr, "[ERROR] plugin log with "+secret("stderr"))
	mode := os.Getenv(canaryMode)
	types := make(map[string]*configschema.Block)
	for _, row := range canaryRows() {
		if row.block != nil {
			types[row.kind] = row.block
		}
	}
	providertest.Serve(providertest.Provider{
		Config: &configschema.Block{Attributes: map[string]*configschema.Attribute{"token": {Type: cty.String, Optional: true, Sensitive: true}}},
		Types:  types,
		Configure: func(config cty.Value) error {
			if token := config.GetAttr("token"); mode == "configure" || token.IsNull() || token.AsString() != secret("token") {
				return errors.New("401 for token " + secret("configure"))
			}
			return nil
		},
		Read: func(kind string, prior cty.Value) (cty.Value, error) {
			switch mode {
			case "read":
				return cty.NilVal, errors.New("cannot decode " + secret("read"))
			case "block":
				if err := os.WriteFile("marker", nil, 0o600); err != nil {
					return cty.NilVal, err
				}
				time.Sleep(time.Minute)
			}
			id := prior.GetAttr("id").AsString()
			for _, row := range canaryRows() {
				if row.kind != kind || row.id != id {
					continue
				}
				state := prior.AsValueMap()
				state["name"] = cty.StringVal("name of " + kind)
				maps.Copy(state, row.state)
				return cty.ObjectVal(state), nil
			}
			return cty.NilVal, errors.New("unknown " + kind)
		},
	})
}

func newCanaryCommand(options ImportOptions) *cobra.Command {
	cmd := &cobra.Command{Use: "canary", RunE: func(*cobra.Command, []string) error {
		return Import(&canaryProvider{}, options, []string{})
	}}
	baseProviderFlags(cmd.PersistentFlags(), &options, "kept,skipped", "")
	return cmd
}

type canaryProvider struct {
	terraformutils.Provider
	renders int
}

func (*canaryProvider) Init([]string) error { return nil }
func (*canaryProvider) GetName() string     { return "canary" }
func (*canaryProvider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{"token": cty.StringVal(secret("token"))})
}
func (*canaryProvider) GetResourceConnections() map[string]map[string][]string { return nil }

// GetProviderData runs once for each destination, while output is staged.
func (p *canaryProvider) GetProviderData(...string) map[string]any {
	p.renders++
	if p.renders == 2 {
		switch os.Getenv(canaryMode) {
		case "render":
			return map[string]any{"provider": make(chan int)}
		case "crash":
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			time.Sleep(time.Minute)
		}
	}
	return map[string]any{}
}

func (*canaryProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{"kept": &canaryService{}, "skipped": &canaryService{}}
}

func (p *canaryProvider) InitService(name string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), name, verbose, p.GetName()) {
		return errors.New("unsupported service")
	}
	return nil
}

type canaryService struct{ terraformutils.Service }

func (s *canaryService) InitResources() error {
	if os.Getenv(canaryMode) == "discovery" {
		return fmt.Errorf(`GET https://api.example.com/?token=%s: 500 {"password":%[1]q}`, secret("discovery"))
	}
	for i, row := range canaryRows() {
		if row.service != s.Name {
			continue
		}
		r := terraformutils.NewResource(row.id, fmt.Sprintf("row%d", i), row.kind, "canary", map[string]string{"id": row.id}, nil, nil)
		s.Resources = append(s.Resources, r)
	}
	return nil
}

// canaryRun is one directory with an installed plugin.
type canaryRun struct {
	t         *testing.T
	dir, temp string
}

func newCanaryRun(t *testing.T) canaryRun {
	t.Helper()
	// Without the name of the test: the plugin socket has a short limit for its path.
	temp, err := os.MkdirTemp("", "canary")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(temp) })
	run := canaryRun{t, t.TempDir(), temp}
	plugin := filepath.Join(run.dir, ".terraform", "providers", "registry.terraform.io", "hashicorp", "canary", "1.0.0", runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(plugin, 0o700); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binary, filepath.Join(plugin, "terraform-provider-canary_v1.0.0")); err != nil {
		t.Fatal(err)
	}
	return run
}

func (run canaryRun) command(mode string, args ...string) (*exec.Cmd, *bytes.Buffer) {
	binary, err := os.Executable()
	if err != nil {
		run.t.Fatal(err)
	}
	cmd := exec.Command(binary, args...)
	cmd.Dir = run.dir
	cmd.Env = []string{canaryCLI + "=1", canaryMode + "=" + mode,
		"HOME=" + run.dir, "TMPDIR=" + run.temp, "PATH=" + os.Getenv("PATH")}
	output := &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = output, output
	return cmd, output
}

// exec runs one command and checks everything that it leaves behind.
func (run canaryRun) exec(mode string, succeeds bool, args ...string) string {
	run.t.Helper()
	cmd, output := run.command(mode, args...)
	err := cmd.Run()
	if (err == nil) != succeeds {
		run.t.Fatalf("%s %v: %v\n%s", mode, args, err, output)
	}
	if mode != "" && mode != "render" && output.Len() == 0 {
		run.t.Errorf("%s %v printed nothing", mode, args)
	}
	run.check(strings.Join(args, " "), output.Bytes())
	return output.String()
}

func (run canaryRun) check(command string, output []byte) {
	run.t.Helper()
	assertNoCanary(run.t, "output of "+command, output)
	run.checkFiles(command)
	left, err := os.ReadDir(run.temp)
	if err != nil {
		run.t.Fatal(err)
	}
	for _, entry := range left {
		run.t.Errorf("%s left the temporary file %s", command, entry.Name())
	}
}

func (run canaryRun) checkFiles(command string) {
	run.t.Helper()
	dir, err := os.OpenRoot(run.dir)
	if err != nil {
		run.t.Fatal(err)
	}
	defer dir.Close()
	err = fs.WalkDir(dir.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Name() == ".terraform" || strings.HasPrefix(entry.Name(), "input-") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if path != "." && info.Mode().Perm()&0o077 != 0 {
			run.t.Errorf("%s: %s has mode %v", command, path, info.Mode())
		}
		assertNoCanary(run.t, command+": name", []byte(path))
		if entry.IsDir() {
			return nil
		}
		data, err := dir.ReadFile(path)
		if err != nil {
			return err
		}
		assertNoCanary(run.t, command+": "+path, data)
		return nil
	})
	if err != nil {
		run.t.Fatal(err)
	}
}

func assertNoCanary(t *testing.T, where string, data []byte) {
	t.Helper()
	known := false
	for _, place := range canaryPlaces {
		value := secret(place)
		for name, form := range map[string]string{
			"text": value, "Base64": strings.TrimRight(base64.StdEncoding.EncodeToString([]byte(value)), "="), "URL": url.QueryEscape("=" + value),
		} {
			if bytes.Contains(data, []byte(form)) {
				known = true
				t.Errorf("%s has the %s canary as %s", where, place, name)
			}
		}
	}
	if !known && bytes.Contains(data, []byte("canary0")) {
		t.Errorf("%s has an unlisted canary", where)
	}
}

func (run canaryRun) stateIDs(root string) []string {
	run.t.Helper()
	var ids []string
	for _, service := range []string{"kept", "skipped"} {
		var state terraformutils.TfStateV4
		if err := json.Unmarshal(savedFile(run.t, filepath.Join(run.dir, root, "canary", service, "terraform.tfstate")), &state); err != nil {
			run.t.Fatal(err)
		}
		for _, r := range state.Resources {
			var attributes struct{ ID string }
			if err := json.Unmarshal(r.Instances[0].Attributes, &attributes); err != nil {
				run.t.Fatal(err)
			}
			ids = append(ids, r.Type+" "+attributes.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func TestNoCredentialLeavesThroughAnyPath(t *testing.T) {
	importing := []string{"canary", "--resources=kept,skipped", "--verbose", "--retry-number=2", "--retry-sleep-ms=0"}
	command := func(name string, extra ...string) []string {
		return append(append([]string{name}, importing...), extra...)
	}
	var kept, skipped []string
	for _, row := range canaryRows() {
		if row.skipped {
			skipped = append(skipped, row.kind)
		} else {
			kept = append(kept, row.kind+" "+row.id)
		}
	}
	slices.Sort(kept)

	run := newCanaryRun(t)
	logs := run.exec("", true, command("import", "--report=import.json", "--path-output=hcl")...)
	for _, kind := range skipped {
		if !strings.Contains(logs, "Skipping "+kind) {
			t.Errorf("no message about the skipped %s", kind)
		}
	}
	// The test must notice a value that is written, or it proves nothing.
	if !strings.Contains(logs, "the generated state contains sensitive values: unlisted") || strings.Contains(logs, unlisted) || strings.Contains(logs, ordinary) {
		t.Errorf("wanted one warning that names the unlisted value:\n%s", logs)
	}
	state := string(savedFile(t, filepath.Join(run.dir, "hcl", "canary", "kept", "terraform.tfstate")))
	if !strings.Contains(state, unlisted) || !strings.Contains(state, ordinary) {
		t.Error("state lost the values that an import keeps")
	}
	if got := run.stateIDs("hcl"); !slices.Equal(got, kept) {
		t.Errorf("imported %v, want %v", got, kept)
	}

	run.exec("", true, command("import", "--output=json", "--report=json.json", "--path-output=json")...)
	run.exec("", true, command("import", "--compact", "--path-pattern={output}", "--path-output=compact")...)
	run.exec("", true, command("plan", "--report=plan.json", "--path-output=saved")...)
	plan := filepath.Join("saved", "canary", "terraformer", "plan.json")
	run.exec("", true, "import", "plan", plan, "--report=replay.json")
	if got := run.stateIDs("saved"); !slices.Equal(got, kept) {
		t.Errorf("replayed %v, want %v", got, kept)
	}

	t.Run("outcome report", func(t *testing.T) {
		run := newCanaryRun(t)
		// An outcome report never replaces a file, so each command has its own.
		outcome := func(file, name string, succeeds bool, mode, want string, extra ...string) {
			args := command(name, append(extra, "--report="+file, "--report-format=outcome")...)
			if mode == "kept" {
				args[slices.Index(args, "--resources=kept,skipped")], mode = "--resources=kept", ""
			}
			run.exec(mode, succeeds, args...)
			data := savedFile(t, filepath.Join(run.dir, file))
			if !bytes.Contains(data, []byte(want)) || bytes.Contains(data, []byte("row")) {
				t.Errorf("%s: wanted an outcome with %s and without names: %s", file, want, data)
			}
		}
		outcome("import.json", "import", true, "", `"credential"`, "--path-output=all")
		for _, name := range []string{"import", "plan"} {
			outcome("refused-"+name+".json", name, false, "", `"credential"`, "--strict")
			outcome("failed-"+name+".json", name, false, "discovery", `"reasons"`, "--strict")
			if _, err := os.Stat(filepath.Join(run.dir, "generated")); !os.IsNotExist(err) {
				t.Errorf("a refused strict %s left output: %v", name, err)
			}
			// Values that are only cleared leave the import complete.
			outcome("complete-"+name+".json", name, true, "kept", `"complete": true`, "--strict", "--path-output=strict-"+name)
		}
	})

	t.Run("requested", func(t *testing.T) {
		run := newCanaryRun(t)
		for _, row := range canaryRows() {
			if !row.skipped || row.kind == "kubernetes_secret_v1" { // imported on request
				continue
			}
			logs := run.exec("", false, command("import", "--report="+row.kind+".json", "--filter=Type="+row.kind+";Name=id;Value='"+row.id+"'")...)
			if !strings.Contains(logs, "cannot import "+row.kind) {
				t.Errorf("no refusal of %s:\n%s", row.kind, logs)
			}
		}
	})

	t.Run("edited plan", func(t *testing.T) {
		var edited map[string]any
		if err := json.Unmarshal(savedFile(t, filepath.Join(run.dir, plan)), &edited); err != nil {
			t.Fatal(err)
		}
		row := edited["ImportedResource"].(map[string]any)["kept"].([]any)
		for i, field := range map[int]string{2: "config_var_values", 3: "primary_access_key", 4: "client_secret"} {
			resource := row[i].(map[string]any)
			for form, attributes := range map[string]any{"Item": resource["Item"], "state": resource["InstanceState"].(map[string]any)["Attributes"]} {
				attributes := attributes.(map[string]any)
				attributes[field] = secret("plan")
				data, err := json.Marshal(edited)
				if err != nil {
					t.Fatal(err)
				}
				delete(attributes, field)
				run := newCanaryRun(t)
				if err := os.WriteFile(filepath.Join(run.dir, "input-plan.json"), data, 0o600); err != nil {
					t.Fatal(err)
				}
				if logs := run.exec("", false, "import", "plan", "input-plan.json", "--report=report.json"); !strings.Contains(logs, "cannot publish") {
					t.Errorf("no refusal of %s in %s:\n%s", field, form, logs)
				}
			}
		}
	})

	for _, mode := range []string{"configure", "discovery", "read", "render"} {
		t.Run("failed "+mode, func(t *testing.T) {
			run := newCanaryRun(t)
			run.exec(mode, false, command("import", "--report=report.json")...)
			if mode != "render" {
				run.exec(mode, false, command("plan", "--report=plan-report.json")...)
			}
			entries, err := filepath.Glob(filepath.Join(run.dir, "generated", "canary", "*", "*"))
			entries = slices.DeleteFunc(entries, func(path string) bool { return filepath.Base(path) == ".terraformer-publish.lock" }) // empty, and kept
			if err != nil || len(entries) != 0 {
				t.Errorf("a failed import left %v, %v", entries, err)
			}
		})
	}

	t.Run("failed replacement", func(t *testing.T) {
		run := newCanaryRun(t)
		run.exec("", true, command("import")...)
		state := filepath.Join(run.dir, "generated", "canary", "kept", "terraform.tfstate")
		before := savedFile(t, state)
		run.exec("render", false, command("import", "--output=json")...)
		if !bytes.Equal(before, savedFile(t, state)) {
			t.Error("a failed publication changed the output")
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		run := newCanaryRun(t)
		cmd, output := run.command("block", command("import", "--report=report.json")...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(run.dir, "marker")
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, err := os.Stat(marker); err == nil {
				break
			}
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				t.Fatalf("the plugin did not start to read:\n%s", output)
			}
		}
		if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err == nil {
			t.Error("a cancelled import succeeded")
		}
		run.check("cancelled import", output.Bytes())
		if _, err := os.Stat(filepath.Join(run.dir, "generated")); !os.IsNotExist(err) {
			t.Errorf("a cancelled import left output: %v", err)
		}
	})

	t.Run("interrupted publication", func(t *testing.T) {
		run := newCanaryRun(t)
		run.exec("", true, command("plan", "--path-output=out")...)
		run.exec("crash", false, "import", "plan", filepath.Join("out", "canary", "terraformer", "plan.json"))
		journals, err := filepath.Glob(filepath.Join(run.dir, "out", "canary", "*", ".terraformer-publish", "new", "terraform.tfstate"))
		if err != nil || len(journals) == 0 {
			t.Fatalf("the interruption left no staged state: %v", err)
		}
		run.exec("", true, "recover", filepath.Join("out", "canary", "kept"), filepath.Join("out", "canary", "skipped"))
		run.exec("", true, "import", "plan", filepath.Join("out", "canary", "terraformer", "plan.json"))
	})

	t.Run("reviews", func(t *testing.T) { checkReviews(t) })
}

// A refresh by Terraform puts credentials back into state. The offline reviews
// read such a state, but must not print it.
func checkReviews(t *testing.T) {
	run := newCanaryRun(t)
	write := func(name string, value any) {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(run.dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	type object = map[string]any
	side := func(name, account, vpc string) object {
		day := "2027-03-01T10:0"
		write("input-"+name+".json", object{
			"version": 2, "provider": "aws", "account": account, "region": "us-east-1",
			"provenance": object{"partition": "aws", "endpoint_region": "us-east-1", "terraformer_version": "0.20.0", "started_at": day + "0:00Z", "completed_at": day + "5:00Z",
				"selected_types": []string{"aws_vpc"}, "read_permissions": object{"aws_vpc": "ec2:DescribeVpcs"}},
			"collections": []object{{"type": "aws_vpc", "status": "complete", "permission": "ec2:DescribeVpcs", "resources": []object{{
				"id": vpc, "name": name, "ownership": "account", "evidence": []string{"caller-account"},
				"config": object{"cidr": "10.0.0.0/16", "tenancy": "default", "secondary_cidrs": "(not set)"}}}}},
		})
		write("input-"+name+".tfstate", object{
			"version": 4, "serial": 1, "lineage": "lineage-" + name,
			"outputs": object{"password": object{"value": secret("report"), "type": "string", "sensitive": true}},
			"resources": []object{
				{"mode": "managed", "type": "aws_vpc", "name": "main", "provider": `provider["registry.terraform.io/hashicorp/aws"]`,
					"instances": []object{{"attributes": object{"id": vpc, "tags": object{"note": secret("report")}}, "private": base64.StdEncoding.EncodeToString([]byte(secret("report")))}}},
				{"mode": "managed", "type": "aws_cognito_user_pool_client", "name": "app", "provider": `provider["registry.terraform.io/hashicorp/aws"]`,
					"instances": []object{{"attributes": object{"id": "client", "client_secret": secret("report")}}}},
			},
		})
		return object{"inventory": "input-" + name + ".json", "states": []string{"input-" + name + ".tfstate"}, "bindings": []string{"1:aws:" + account + ":us-east-1"}}
	}
	east, west := side("east", "111111111111", "vpc-11111111"), side("west", "222222222222", "vpc-22222222")
	write("input-pairs.json", object{
		"left": object{"account": "111111111111", "region": "us-east-1"}, "right": object{"account": "222222222222", "region": "us-east-1"},
		"pairs": []object{{"logical_id": "main", "type": "aws_vpc", "left": "vpc-11111111", "right": "vpc-22222222"}},
	})
	write("input-review.json", object{"version": 1, "source": east, "destination": west, "mapping": "input-pairs.json"})

	formats := []string{"json", "markdown"}
	if strings.Contains(run.exec("", true, "assess", "--help"), "html") {
		formats = append(formats, "html")
	}
	for _, format := range formats {
		out := run.exec("", true, "assess", "--manifest", "input-review.json", "--format", format, "--private-report", "private-"+format+".json")
		if len(out) < 200 {
			t.Errorf("assess printed no %s report: %s", format, out)
		}
	}
	for _, args := range [][]string{
		{"adopt", "--inventory", "input-east.json", "--state", "input-east.tfstate"},
		{"adopt", "--inventory", "input-east.json", "--state", "input-east.tfstate", "--format", "json"},
		{"graph", "--inventory", "input-east.json"},
		{"compare", "input-east.json", "input-west.json", "--mapping", "input-pairs.json", "--json"},
		// Each of these reads the state as something else, and fails.
		{"adopt", "--inventory", "input-east.tfstate", "--state", "input-east.tfstate"},
		{"compare", "input-east.tfstate", "input-west.tfstate"},
		{"import", "plan", "input-east.tfstate"},
	} {
		cmd, output := run.command("", args...)
		_ = cmd.Run()
		if output.Len() == 0 {
			t.Errorf("%v printed nothing", args)
		}
		run.check(strings.Join(args, " "), output.Bytes())
	}
}
