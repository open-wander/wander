// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/open-wander/wander/api"
)

const hvBase = "/ui/host-volumes"

func hvRegisteredInfo() *api.HostVolume {
	volume := hvInfo()
	volume.ID, volume.Name, volume.NodeID, volume.PluginID = hvVolB, "data-b", hvNodeB, ""
	volume.Origin = api.HostVolumeOriginRegistered
	return volume
}

func hvActionBackend() *hvBackend {
	return &hvBackend{
		volumes: hvStubs(),
		claims:  hvClaims(),
		info:    map[string]*api.HostVolume{hvVolA: hvInfo(), hvVolB: hvRegisteredInfo()},
	}
}

// hvPost sends an htmx form post through the real router.
func hvPost(t *testing.T, handler http.Handler, path string, form url.Values, token string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set(HXRequest, "true")
	if token != "" {
		request.Header.Set(XNomadToken, token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func hvCreateForm(step string) url.Values {
	return url.Values{
		"step": {step}, "name": {"data-new"}, "namespace": {"team"}, "plugin_id": {"mkdir"},
		"node_pool": {"pool-a"}, "capacity_min": {"1 GiB"}, "capacity_max": {"2 GiB"},
		"cap_attachment": {"file-system", ""}, "cap_access": {"single-node-writer", ""},
		"param_key": {"mode", ""}, "param_value": {"fast", ""},
		"con_ltarget": {"${attr.kernel.name}", ""}, "con_operand": {"=", ""}, "con_rtarget": {"linux", ""},
	}
}

func hvRegisterForm(step string) url.Values {
	return url.Values{
		"step": {step}, "name": {"data-reg"}, "namespace": {"team"}, "node_id": {hvNodeA},
		"host_path": {"/srv/existing"}, "cap_attachment": {"file-system"}, "cap_access": {"single-node-writer"},
	}
}

func hvWithout(form url.Values, keys ...string) url.Values {
	out := url.Values{}
	for key, values := range form {
		out[key] = values
	}
	for _, key := range keys {
		out.Del(key)
	}
	return out
}

// hvAssertRedirect checks the HX-Redirect path and namespace. The region is
// always added, so it is not compared.
func hvAssertRedirect(t *testing.T, response *httptest.ResponseRecorder, want string) {
	t.Helper()
	got, err := url.Parse(response.Header().Get(HXRedirect))
	wantURL, _ := url.Parse(want)
	if err != nil || got.Path != wantURL.Path || got.Query().Get("namespace") != wantURL.Query().Get("namespace") {
		t.Errorf("HX-Redirect = %q, want path and namespace of %q", response.Header().Get(HXRedirect), want)
	}
}

func hvOnlyWrite(t *testing.T, backend *hvBackend) hvWrite {
	t.Helper()
	if len(backend.writes) != 1 {
		t.Fatalf("API writes = %+v, want exactly one", backend.writes)
	}
	return backend.writes[0]
}

var (
	hvInputTag  = regexp.MustCompile(`<input[^>]*>`)
	hvSelectTag = regexp.MustCompile(`(?s)<select[^>]*name="([^"]*)"[^>]*>(.*?)</select>`)
	hvAttr      = func(tag, name string) (string, bool) {
		match := regexp.MustCompile(`\b` + name + `="([^"]*)"`).FindStringSubmatch(tag)
		if match == nil {
			return "", false
		}
		return html.UnescapeString(match[1]), true
	}
)

// hvFormValues reads back what a browser would submit from the rendered form,
// so a test can prove that a pre-filled form round-trips.
func hvFormValues(body string) url.Values {
	values := url.Values{}
	for _, tag := range hvInputTag.FindAllString(body, -1) {
		name, ok := hvAttr(tag, "name")
		if !ok {
			continue
		}
		if kind, _ := hvAttr(tag, "type"); kind == "checkbox" || kind == "submit" {
			continue
		}
		value, _ := hvAttr(tag, "value")
		values.Add(name, value)
	}
	for _, match := range hvSelectTag.FindAllStringSubmatch(body, -1) {
		selected := ""
		for _, option := range regexp.MustCompile(`<option[^>]*>`).FindAllString(match[2], -1) {
			if strings.Contains(option, " selected") {
				selected, _ = hvAttr(option, "value")
			}
		}
		values.Add(html.UnescapeString(match[1]), selected)
	}
	return values
}

func TestHostVolumeActionRoutes(t *testing.T) {
	handler := hvTestHandler(t, hvActionBackend())
	for _, test := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, hvBase + "/create?namespace=team", http.StatusOK},
		{http.MethodGet, hvBase + "/register?namespace=team", http.StatusOK},
		{http.MethodGet, hvBase + "/" + hvVolA + "/edit?namespace=team", http.StatusOK},
		{http.MethodPut, hvBase + "/create", http.StatusMethodNotAllowed},
		{http.MethodGet, hvBase + "/" + hvVolA + "/delete?namespace=team", http.StatusMethodNotAllowed},
		{http.MethodGet, hvBase + "/" + hvVolA + "/claims/claim-1/delete?namespace=team", http.StatusMethodNotAllowed},
		{http.MethodGet, hvBase + "/" + hvVolA + "/unknown", http.StatusNotFound},
		{http.MethodGet, hvBase + "/" + hvVolA + "/claims/claim-1", http.StatusNotFound},
		{http.MethodGet, hvBase + "/" + hvVolA + "/edit/extra", http.StatusNotFound},
		{http.MethodPost, hvBase + "/" + hvVolA, http.StatusMethodNotAllowed},
		{http.MethodPost, hvBase, http.StatusMethodNotAllowed},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			hvServeMethod(t, handler, test.method, test.path, false, "", test.want)
		})
	}
}

func TestHostVolumeCreateReviewStepShowsValuesAndWritesNothing(t *testing.T) {
	backend := hvActionBackend()
	response := hvPost(t, hvTestHandler(t, backend), hvBase+"/create?namespace=team", hvCreateForm("review"), "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	body := response.Body.String()
	assertContainsAll(t, body, "Review", "data-new", "mkdir", "pool-a", "1 GiB", "2 GiB", "file-system", "single-node-writer", "mode", "fast", "Confirm and create",
		// The step travels with the button, so a post made without htmx still confirms.
		`name="step" value="confirm"`, `name="step" value="form"`)
	if strings.Contains(body, "will not be copied or modified") {
		t.Error("the create review must not carry the register sentence")
	}
	if got := hvFormValues(body); got.Get("name") != "data-new" || got.Get("plugin_id") != "mkdir" || got.Get("step") != "" {
		t.Errorf("review hidden inputs = %v", got)
	}
	if len(backend.writes) != 0 {
		t.Fatalf("review wrote to the API: %+v", backend.writes)
	}
}

func TestHostVolumeRegisterReviewSaysContentsAreNotTouched(t *testing.T) {
	backend := hvActionBackend()
	response := hvPost(t, hvTestHandler(t, backend), hvBase+"/register?namespace=team", hvRegisterForm("review"), "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	assertContainsAll(t, response.Body.String(),
		"The existing path will be added to Wander state. Its contents will not be copied or modified.",
		"/srv/existing", "Confirm and register")
	if len(backend.writes) != 0 {
		t.Fatalf("review wrote to the API: %+v", backend.writes)
	}
}

func TestHostVolumeFormsRejectInvalidInputBeforeReview(t *testing.T) {
	for _, test := range []struct {
		name     string
		path     string
		form     url.Values
		wantText []string
		wantName []string
	}{
		{"create without required fields", "/create", url.Values{"step": {"review"}, "namespace": {"team"}},
			[]string{"Name is required", "Plugin ID is required", "Add at least one capability"}, []string{"name", "plugin_id"}},
		{"create min above max", "/create", func() url.Values {
			f := hvCreateForm("review")
			f.Set("capacity_min", "3 GiB")
			return f
		}(), []string{"Minimum capacity must not exceed the maximum"}, []string{"capacity_max"}},
		{"create unreadable capacity", "/create", func() url.Values {
			f := hvCreateForm("review")
			f.Set("capacity_min", "lots")
			return f
		}(), []string{"Enter a size such as 512 MiB or 2 GiB"}, []string{"capacity_min"}},
		{"create half a capability row", "/create", func() url.Values {
			f := hvCreateForm("review")
			f.Set("cap_access", "")
			return f
		}(), []string{"Choose both an attachment mode and an access mode"}, []string{"cap_access"}},
		{"create duplicate parameter keys", "/create", func() url.Values {
			f := hvCreateForm("review")
			f["param_key"], f["param_value"] = []string{"mode", "mode"}, []string{"a", "b"}
			return f
		}(), []string{"Parameter keys must be unique"}, []string{"param_key"}},
		{"create parameter value without key", "/create", func() url.Values {
			f := hvCreateForm("review")
			f["param_key"], f["param_value"] = []string{"", ""}, []string{"orphan", ""}
			return f
		}(), []string{"Parameter keys must not be empty"}, []string{"param_key"}},
		{"create wildcard namespace", "/create", func() url.Values {
			f := hvCreateForm("review")
			f.Set("namespace", "*")
			return f
		}(), []string{"Choose one namespace; the wildcard is not allowed"}, []string{"namespace"}},
		{"register without node and path", "/register", hvWithout(hvRegisterForm("review"), "node_id", "host_path"),
			[]string{"Node ID is required", "Host path is required"}, []string{"node_id", "host_path"}},
		{"register relative path", "/register", func() url.Values {
			f := hvRegisterForm("review")
			f.Set("host_path", "relative/dir")
			return f
		}(), []string{"Host path must be an absolute path"}, []string{"host_path"}},
		{"register NUL in path", "/register", func() url.Values {
			f := hvRegisterForm("review")
			f.Set("host_path", "/srv/a\x00b")
			return f
		}(), []string{"Host path must not contain a NUL character"}, []string{"host_path"}},
		{"confirm validates again", "/create", hvWithout(hvCreateForm("confirm"), "name"),
			[]string{"Name is required"}, []string{"name"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend := hvActionBackend()
			response := hvPost(t, hvTestHandler(t, backend), hvBase+test.path+"?namespace=team", test.form, "")
			if response.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", response.Code, response.Body)
			}
			body := response.Body.String()
			assertContainsAll(t, body, test.wantText...)
			// A summary at the top links to each field; the message also sits
			// next to its input and the input points at it.
			assertContainsAll(t, body, `role="alert"`, "There is a problem with the volume")
			for _, name := range test.wantName {
				assertContainsAll(t, body, `aria-describedby="hv-error-`+name)
			}
			if len(backend.writes) != 0 {
				t.Fatalf("invalid input reached the API: %+v", backend.writes)
			}
		})
	}
}

func TestHostVolumeCreateConfirmSendsTheVolumeToTheCreateEndpoint(t *testing.T) {
	backend := hvActionBackend()
	// The page namespace is the wildcard; the write must still carry the
	// namespace of the volume.
	response := hvPost(t, hvTestHandler(t, backend), hvBase+"/create?namespace=*", hvCreateForm("confirm"), "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	write := hvOnlyWrite(t, backend)
	if write.Method != http.MethodPut || write.Path != "/v1/volume/host/create" {
		t.Fatalf("API call = %s %s", write.Method, write.Path)
	}
	query, _ := url.ParseQuery(write.Query)
	if query.Get("namespace") != "team" {
		t.Errorf("write namespace = %q, want team (query %q)", query.Get("namespace"), write.Query)
	}
	var request api.HostVolumeCreateRequest
	if err := json.Unmarshal([]byte(write.Body), &request); err != nil || request.Volume == nil {
		t.Fatalf("body %q: %v", write.Body, err)
	}
	volume := request.Volume
	if volume.Type != "host" || volume.Name != "data-new" || volume.Namespace != "team" || volume.PluginID != "mkdir" ||
		volume.NodePool != "pool-a" || volume.ID != "" || volume.NodeID != "" {
		t.Errorf("volume = %+v", volume)
	}
	if volume.RequestedCapacityMinBytes != hvGiB || volume.RequestedCapacityMaxBytes != 2*hvGiB {
		t.Errorf("capacity = %d..%d", volume.RequestedCapacityMinBytes, volume.RequestedCapacityMaxBytes)
	}
	if len(volume.RequestedCapabilities) != 1 || volume.RequestedCapabilities[0].AccessMode != api.HostVolumeAccessModeSingleNodeWriter {
		t.Errorf("capabilities = %+v", volume.RequestedCapabilities)
	}
	if len(volume.Constraints) != 1 || volume.Constraints[0].RTarget != "linux" || volume.Parameters["mode"] != "fast" || len(volume.Parameters) != 1 {
		t.Errorf("constraints %+v parameters %v", volume.Constraints, volume.Parameters)
	}
	hvAssertRedirect(t, response, hvBase+"/"+hvNewID+"?namespace=team")
}

func TestHostVolumeRegisterConfirmSendsTheVolumeToTheRegisterEndpoint(t *testing.T) {
	backend := hvActionBackend()
	response := hvPost(t, hvTestHandler(t, backend), hvBase+"/register?namespace=team", hvRegisterForm("confirm"), "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	write := hvOnlyWrite(t, backend)
	if write.Method != http.MethodPut || write.Path != "/v1/volume/host/register" {
		t.Fatalf("API call = %s %s", write.Method, write.Path)
	}
	var request api.HostVolumeRegisterRequest
	if err := json.Unmarshal([]byte(write.Body), &request); err != nil || request.Volume == nil {
		t.Fatalf("body %q: %v", write.Body, err)
	}
	volume := request.Volume
	if volume.Type != "host" || volume.NodeID != hvNodeA || volume.HostPath != "/srv/existing" || volume.PluginID != "" || volume.Name != "data-reg" {
		t.Errorf("volume = %+v", volume)
	}
	hvAssertRedirect(t, response, hvBase+"/"+hvNewID+"?namespace=team")
}

func TestHostVolumeEditPrefillsAndRoundTripsEveryReplacedField(t *testing.T) {
	backend := hvActionBackend()
	handler := hvTestHandler(t, backend)
	body := hvServe(t, handler, hvBase+"/"+hvVolA+"/edit?namespace=team", false, "", http.StatusOK)
	assertContainsAll(t, body, "Edit dynamic host volume", hvVolA, "data-a", "mkdir", "pool-a", "${attr.kernel.name}", "linux")
	// Operator values are text, never markup.
	hvRefuteAll(t, body, `<script>alert("path")`, hvAttrVal)

	form := hvFormValues(body)
	if form.Get("id") != "" {
		t.Errorf("the volume ID must not travel in a form field the user can change: %v", form)
	}
	form.Set("step", "confirm")
	// A user edit of the two editable scalar fields.
	form.Set("capacity_max", "4 GiB")
	response := hvPost(t, handler, hvBase+"/"+hvVolA+"/edit?namespace=team", form, "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	write := hvOnlyWrite(t, backend)
	if write.Method != http.MethodPut || write.Path != "/v1/volume/host/create" {
		t.Fatalf("a plugin-created volume must be updated through create, got %s %s", write.Method, write.Path)
	}
	var request api.HostVolumeCreateRequest
	if err := json.Unmarshal([]byte(write.Body), &request); err != nil || request.Volume == nil {
		t.Fatal(err)
	}
	volume, stored := request.Volume, hvInfo()
	if volume.ID != hvVolA || volume.Name != stored.Name || volume.PluginID != stored.PluginID || volume.Namespace != "team" ||
		volume.NodeID != stored.NodeID || volume.NodePool != stored.NodePool || volume.Type != "host" {
		t.Errorf("identity fields = %+v", volume)
	}
	if volume.RequestedCapacityMinBytes != stored.RequestedCapacityMinBytes || volume.RequestedCapacityMaxBytes != 4*hvGiB {
		t.Errorf("capacity = %d..%d", volume.RequestedCapacityMinBytes, volume.RequestedCapacityMaxBytes)
	}
	if len(volume.Constraints) != 1 || volume.Constraints[0].LTarget != "${attr.kernel.name}" || volume.Constraints[0].Operand != "=" {
		t.Errorf("constraints were not round-tripped: %+v", volume.Constraints)
	}
	if len(volume.RequestedCapabilities) != 1 {
		t.Errorf("capabilities were not round-tripped: %+v", volume.RequestedCapabilities)
	}
	if len(volume.Parameters) != len(stored.Parameters) || volume.Parameters["alpha"] != hvAttrVal || volume.Parameters["zeta"] != stored.Parameters["zeta"] {
		t.Errorf("parameters were not round-tripped: %v", volume.Parameters)
	}
}

func TestHostVolumeEditIgnoresPostedImmutableFieldsAndUsesTheStoredVolume(t *testing.T) {
	backend := hvActionBackend()
	form := hvCreateForm("confirm")
	form.Set("name", "renamed")
	form.Set("plugin_id", "other-plugin")
	form.Set("namespace", "elsewhere")
	response := hvPost(t, hvTestHandler(t, backend), hvBase+"/"+hvVolA+"/edit?namespace=team", form, "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	var request api.HostVolumeCreateRequest
	_ = json.Unmarshal([]byte(hvOnlyWrite(t, backend).Body), &request)
	if v := request.Volume; v.Name != "data-a" || v.PluginID != "mkdir" || v.Namespace != "team" || v.ID != hvVolA {
		t.Errorf("immutable fields came from the form: %+v", v)
	}
}

func TestHostVolumeEditOfARegisteredVolumeUsesRegister(t *testing.T) {
	backend := hvActionBackend()
	handler := hvTestHandler(t, backend)
	body := hvServe(t, handler, hvBase+"/"+hvVolB+"/edit?namespace=team", false, "", http.StatusOK)
	assertContainsAll(t, body, "data-b", hvNodeB)
	form := hvFormValues(body)
	form.Set("step", "confirm")
	if response := hvPost(t, handler, hvBase+"/"+hvVolB+"/edit?namespace=team", form, ""); response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	write := hvOnlyWrite(t, backend)
	if write.Path != "/v1/volume/host/register" {
		t.Fatalf("a registered volume must be updated through register, got %s", write.Path)
	}
	var request api.HostVolumeRegisterRequest
	_ = json.Unmarshal([]byte(write.Body), &request)
	if v := request.Volume; v.ID != hvVolB || v.HostPath != hvScript || v.PluginID != "" || v.NodeID != hvNodeB {
		t.Errorf("volume = %+v", v)
	}
}

func TestHostVolumeWriteErrorsAreShownInsideTheForm(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		text   string
		want   []string
		refute []string
	}{
		{"validation by the server", http.StatusBadRequest, "invalid volume: PluginID: required", []string{"invalid volume: PluginID: required"}, nil},
		{"conflict", http.StatusConflict, "volume is in use", []string{"volume is in use"}, nil},
		{"plugin error escaped under a fixed prefix", http.StatusInternalServerError, `plugin failed <img src=x onerror=alert(1)>`,
			[]string{"The plugin or the cluster reported an error:", "plugin failed &lt;img src=x onerror=alert(1)&gt;"},
			[]string{"<img src=x", "/srv/"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend := hvActionBackend()
			backend.writeStatus, backend.writeText = test.status, test.text
			response := hvPost(t, hvTestHandler(t, backend), hvBase+"/create?namespace=team", hvCreateForm("confirm"), "")
			if response.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", response.Code, response.Body)
			}
			body := response.Body.String()
			assertContainsAll(t, body, test.want...)
			hvRefuteAll(t, body, test.refute...)
			assertContainsAll(t, body, `data-hv-form`, `value="data-new"`)
			if response.Header().Get(HXRedirect) != "" {
				t.Error("a failed write must not redirect")
			}
		})
	}
}

func TestHostVolumeForbiddenWriteShowsTheForbiddenStateNamingTheCapability(t *testing.T) {
	backend := hvActionBackend()
	backend.writeStatus, backend.writeText = http.StatusForbidden, "Permission denied"
	response := hvPost(t, hvTestHandler(t, backend), hvBase+"/register?namespace=team", hvRegisterForm("confirm"), "")
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", response.Code, response.Body)
	}
	body := response.Body.String()
	assertContainsAll(t, body, "Access denied", "host-volume-register", "team")
	hvRefuteAll(t, body, "cluster", "unavailable")
}

func TestHostVolumeWritesAreRefusedWithoutTheCapabilityBeforeCallingTheAPI(t *testing.T) {
	for _, test := range []struct {
		name  string
		token string
		path  string
		form  url.Values
		want  string
	}{
		{"read-only token cannot create", hvTeamToken, "/create", hvCreateForm("confirm"), "host-volume-create"},
		{"read-only token cannot register", hvTeamToken, "/register", hvRegisterForm("confirm"), "host-volume-register"},
		{"create-only token cannot register", hvCreateToken, "/register", hvRegisterForm("confirm"), "host-volume-register"},
		{"read-only token cannot delete", hvTeamToken, "/" + hvVolA + "/delete", url.Values{}, "host-volume-delete"},
		{"create-only token cannot delete", hvCreateToken, "/" + hvVolA + "/delete", url.Values{}, "host-volume-delete"},
		{"read-only token cannot delete a claim", hvTeamToken, "/" + hvVolA + "/claims/claim-1/delete", url.Values{}, "host-volume-write"},
		{"read-only token cannot edit a plugin volume", hvTeamToken, "/" + hvVolA + "/edit", hvCreateForm("confirm"), "host-volume-create"},
		{"create token cannot edit a registered volume", hvCreateToken, "/" + hvVolB + "/edit", hvCreateForm("confirm"), "host-volume-register"},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend := hvActionBackend()
			response := hvPost(t, hvTestHandler(t, backend), hvBase+test.path+"?namespace=team", test.form, test.token)
			if response.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403: %s", response.Code, response.Body)
			}
			assertContainsAll(t, response.Body.String(), test.want)
			if len(backend.writes) != 0 {
				t.Fatalf("a forbidden request reached the API: %+v", backend.writes)
			}
		})
	}
}

func TestHostVolumeGrantedTokensCanWrite(t *testing.T) {
	// register implies create; write implies create, register and delete.
	for _, test := range []struct {
		token, path string
		form        url.Values
		wantPath    string
	}{
		{hvRegisterToken, "/create", hvCreateForm("confirm"), "/v1/volume/host/create"},
		{hvRegisterToken, "/register", hvRegisterForm("confirm"), "/v1/volume/host/register"},
		{hvWriterToken, "/" + hvVolA + "/delete", url.Values{}, "/v1/volume/host/" + hvVolA + "/delete"},
		{hvWriterToken, "/" + hvVolA + "/claims/claim-1/delete", url.Values{}, "/v1/volumes/claim/claim-1"},
	} {
		backend := hvActionBackend()
		response := hvPost(t, hvTestHandler(t, backend), hvBase+test.path+"?namespace=team", test.form, test.token)
		if response.Code != http.StatusOK {
			t.Fatalf("%s %s: status = %d: %s", test.token, test.path, response.Code, response.Body)
		}
		if write := hvOnlyWrite(t, backend); write.Path != test.wantPath {
			t.Errorf("%s: API path = %s, want %s", test.path, write.Path, test.wantPath)
		}
	}
}

func TestHostVolumeDeleteFollowsTheStoredOrigin(t *testing.T) {
	for _, test := range []struct {
		name     string
		id       string
		mutate   func(*hvBackend)
		wantPath string
		wantCode int
	}{
		{"plugin-created is deleted", hvVolA, nil, "/v1/volume/host/" + hvVolA + "/delete", http.StatusOK},
		{"registered is deregistered", hvVolB, nil, "/v1/volume/host/" + hvVolB + "/deregister", http.StatusOK},
		{"unknown origin has no destructive action", hvVolA, func(b *hvBackend) { b.info[hvVolA].Origin = "" }, "", http.StatusUnprocessableEntity},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend := hvActionBackend()
			if test.mutate != nil {
				test.mutate(backend)
			}
			// The form claims the opposite origin; it must be ignored.
			form := url.Values{"origin": {"registered"}, "plugin_id": {""}}
			if test.id == hvVolB {
				form = url.Values{"origin": {"plugin-created"}, "plugin_id": {"mkdir"}}
			}
			response := hvPost(t, hvTestHandler(t, backend), hvBase+"/"+test.id+"/delete?namespace=team", form, "")
			if response.Code != test.wantCode {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.wantCode, response.Body)
			}
			if test.wantPath == "" {
				if len(backend.writes) != 0 {
					t.Fatalf("unexpected writes %+v", backend.writes)
				}
				return
			}
			write := hvOnlyWrite(t, backend)
			if write.Method != http.MethodDelete || write.Path != test.wantPath || strings.Contains(write.Query, "force") {
				t.Fatalf("API call = %+v", write)
			}
			if query, _ := url.ParseQuery(write.Query); query.Get("namespace") != "team" {
				t.Errorf("write namespace = %q", write.Query)
			}
			hvAssertRedirect(t, response, hvBase+"?namespace=team")
		})
	}
}

func TestHostVolumeSingleVolumeWritesRefuseTheWildcardNamespace(t *testing.T) {
	for _, path := range []string{
		"/" + hvVolA + "/delete", "/" + hvVolA + "/edit", "/" + hvVolA + "/claims/claim-1/delete",
	} {
		backend := hvActionBackend()
		response := hvPost(t, hvTestHandler(t, backend), hvBase+path+"?namespace=*", hvCreateForm("confirm"), "")
		if response.Code == http.StatusOK || len(backend.writes) != 0 || len(backend.infoCalls) != 0 {
			t.Errorf("%s: status = %d, writes = %+v, info calls = %v", path, response.Code, backend.writes, backend.infoCalls)
		}
		assertContainsAll(t, response.Body.String(), "single namespace")
	}
}

func TestHostVolumeDeleteShowsServerRefusalsAsReturned(t *testing.T) {
	for status, text := range map[int]string{http.StatusConflict: "volume has live claims", http.StatusBadRequest: "force is needed"} {
		backend := hvActionBackend()
		backend.writeStatus, backend.writeText = status, text
		response := hvPost(t, hvTestHandler(t, backend), hvBase+"/"+hvVolA+"/delete?namespace=team", url.Values{}, "")
		if response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d: %s", response.Code, response.Body)
		}
		assertContainsAll(t, response.Body.String(), text)
		hvRefuteAll(t, response.Body.String(), "force=true", "Force")
	}
}

func TestHostVolumeClaimDeleteChecksTheClaimBelongsToTheVolume(t *testing.T) {
	backend := hvActionBackend()
	handler := hvTestHandler(t, backend)
	response := hvPost(t, handler, hvBase+"/"+hvVolA+"/claims/claim-1/delete?namespace=team", url.Values{}, "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	write := hvOnlyWrite(t, backend)
	if write.Method != http.MethodDelete || write.Path != "/v1/volumes/claim/claim-1" {
		t.Fatalf("API call = %+v", write)
	}
	if query, _ := url.ParseQuery(write.Query); query.Get("namespace") != "team" {
		t.Errorf("write namespace = %q", write.Query)
	}
	hvAssertRedirect(t, response, hvBase+"/"+hvVolA+"?namespace=team")

	backend.writes = nil
	// claim-3 belongs to another volume of the same name.
	response = hvPost(t, handler, hvBase+"/"+hvVolA+"/claims/claim-3/delete?namespace=team", url.Values{}, "")
	if response.Code != http.StatusNotFound || len(backend.writes) != 0 {
		t.Fatalf("foreign claim: status = %d, writes = %+v", response.Code, backend.writes)
	}
}

func TestHostVolumePostsRequireAnHTMXOrSameOriginRequest(t *testing.T) {
	for _, test := range []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"plain cross-site form post", map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"no htmx header and no origin", nil, http.StatusForbidden},
		{"foreign origin without htmx header", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"htmx header from a cross-site context", map[string]string{HXRequest: "true", "Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"same-origin native form post", map[string]string{"Origin": "http://example.com"}, http.StatusOK},
		{"native form post behind a proxy that rewrites the host", map[string]string{"Origin": "https://wander.example", "Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		{"same-site but not same-origin without htmx", map[string]string{"Origin": "https://other.example.com", "Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{"htmx request", map[string]string{HXRequest: "true", "Sec-Fetch-Site": "same-origin"}, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend := hvActionBackend()
			request := httptest.NewRequest(http.MethodPost, hvBase+"/"+hvVolA+"/delete?namespace=team", strings.NewReader(""))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			for key, value := range test.headers {
				request.Header.Set(key, value)
			}
			response := httptest.NewRecorder()
			hvTestHandler(t, backend).ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.want, response.Body)
			}
			if test.want == http.StatusForbidden && len(backend.writes) != 0 {
				t.Fatalf("a refused request reached the API: %+v", backend.writes)
			}
		})
	}
}

func TestHostVolumeDetailActionsFollowCapabilityOriginAndState(t *testing.T) {
	hasAction := func(body, action string) bool { return strings.Contains(body, `data-hv-action="`+action+`"`) }
	for _, test := range []struct {
		name   string
		token  string
		id     string
		mutate func(*hvBackend)
		want   map[string]bool
	}{
		{"acl disabled plugin volume", "", hvVolA, nil, map[string]bool{"edit": true, "delete": true, "deregister": false, "claim-delete": true}},
		{"acl disabled registered volume", "", hvVolB, nil, map[string]bool{"edit": true, "delete": false, "deregister": true, "claim-delete": true}},
		{"read only", hvTeamToken, hvVolA, nil, map[string]bool{"edit": false, "delete": false, "deregister": false, "claim-delete": false}},
		{"write grants everything", hvWriterToken, hvVolA, nil, map[string]bool{"edit": true, "delete": true, "claim-delete": true}},
		{"create only edits a plugin volume", hvCreateToken, hvVolA, nil, map[string]bool{"edit": true, "delete": false, "claim-delete": false}},
		{"register implies create so it edits a plugin volume", hvRegisterToken, hvVolA, nil, map[string]bool{"edit": true, "delete": false}},
		{"register only edits a registered volume", hvRegisterToken, hvVolB, nil, map[string]bool{"edit": true, "deregister": false}},
		{"not ready volume has no edit", "", hvVolA, func(b *hvBackend) { b.info[hvVolA].State = api.HostVolumeStatePending }, map[string]bool{"edit": false, "delete": true}},
		{"unknown origin has no destructive action", "", hvVolA, func(b *hvBackend) { b.info[hvVolA].Origin = "" },
			map[string]bool{"delete": false, "deregister": false, "edit": false}},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend := hvActionBackend()
			if test.mutate != nil {
				test.mutate(backend)
			}
			body := hvServe(t, hvTestHandler(t, backend), hvBase+"/"+test.id+"?namespace=team", false, test.token, http.StatusOK)
			for action, want := range test.want {
				if got := hasAction(body, action); got != want {
					t.Errorf("action %q visible = %t, want %t", action, got, want)
				}
			}
		})
	}
}

func TestHostVolumeDetailDialogsNameTheTargetAndWhatIsAffected(t *testing.T) {
	handler := hvTestHandler(t, hvActionBackend())
	plugin := hvServe(t, handler, hvBase+"/"+hvVolA+"?namespace=team", false, "", http.StatusOK)
	assertContainsAll(t, plugin,
		"Delete dynamic host volume", "data-a", hvVolA, "team", hvNodeA,
		"The plugin will delete the volume and its data.",
		`hx-post="/ui/host-volumes/`+hvVolA+`/delete?namespace=team"`,
		"Delete claim", "claim-1", "web", "app",
		"Only the claim is removed. The volume and its data are not affected.",
		`hx-post="/ui/host-volumes/`+hvVolA+`/claims/claim-1/delete?namespace=team"`,
		`href="/ui/host-volumes/`+hvVolA+`/edit?namespace=team"`)
	hvRefuteAll(t, plugin, "Deregister dynamic host volume")

	registered := hvServe(t, handler, hvBase+"/"+hvVolB+"?namespace=team", false, "", http.StatusOK)
	assertContainsAll(t, registered, "Deregister dynamic host volume", "data-b",
		"The record is removed from Wander state. The directory on the node is kept and its contents are not changed.",
		`hx-post="/ui/host-volumes/`+hvVolB+`/delete?namespace=team"`)
	hvRefuteAll(t, registered, "The plugin will delete the volume")
}

func TestHostVolumeListShowsCreateAndRegisterOnlyWhenPermitted(t *testing.T) {
	for _, test := range []struct {
		name, token, path        string
		wantCreate, wantRegister bool
	}{
		{"acl disabled", "", "?namespace=team", true, true},
		{"read only", hvTeamToken, "?namespace=team", false, false},
		{"register implies create", hvRegisterToken, "?namespace=team", true, true},
		{"create only", hvCreateToken, "?namespace=team", true, false},
		{"wildcard offers both and the form picks the namespace", hvTeamToken, "?namespace=*", true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := hvServe(t, hvTestHandler(t, hvActionBackend()), hvBase+test.path, false, test.token, http.StatusOK)
			if got := strings.Contains(body, `data-hv-action="create"`); got != test.wantCreate {
				t.Errorf("create visible = %t, want %t", got, test.wantCreate)
			}
			if got := strings.Contains(body, `data-hv-action="register"`); got != test.wantRegister {
				t.Errorf("register visible = %t, want %t", got, test.wantRegister)
			}
		})
	}
}

func TestHostVolumeFormPagesAreForbiddenWithoutTheCapability(t *testing.T) {
	handler := hvTestHandler(t, hvActionBackend())
	body := hvServe(t, handler, hvBase+"/create?namespace=team", false, hvTeamToken, http.StatusForbidden)
	assertContainsAll(t, body, "host-volume-create")
	body = hvServe(t, handler, hvBase+"/register?namespace=team", false, hvCreateToken, http.StatusForbidden)
	assertContainsAll(t, body, "host-volume-register")
}

func TestHostVolumeReviewEscapesOperatorValues(t *testing.T) {
	form := hvRegisterForm("review")
	form.Set("host_path", hvScript)
	form.Set("name", hvAttrVal)
	response := hvPost(t, hvTestHandler(t, hvActionBackend()), hvBase+"/register?namespace=team", form, "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	body := response.Body.String()
	hvRefuteAll(t, body, `<script>alert("path")`, `" onmouseover="`)
	assertContainsAll(t, body, "&lt;script&gt;")
}

func TestHostVolumeWritesCarryTheNamespaceAndRegionOfTheTarget(t *testing.T) {
	// The page asks for the wildcard namespace and a region; every write must
	// still name the namespace of its volume or claim and keep the region.
	for _, test := range []struct {
		name, path string
		form       url.Values
		wantNS     string
	}{
		{"create", "/create", hvCreateForm("confirm"), "team"},
		{"register", "/register", hvRegisterForm("confirm"), "team"},
		{"delete", "/" + hvVolA + "/delete", url.Values{}, "team"},
		{"claim delete", "/" + hvVolA + "/claims/claim-1/delete", url.Values{}, "team"},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend := hvActionBackend()
			page := "?namespace=*&region=east"
			if test.name == "delete" || test.name == "claim delete" {
				// A single volume needs a concrete namespace to be found.
				page = "?namespace=team&region=east"
			}
			response := hvPost(t, hvTestHandler(t, backend), hvBase+test.path+page, test.form, "")
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", response.Code, response.Body)
			}
			query, _ := url.ParseQuery(hvOnlyWrite(t, backend).Query)
			if query.Get("namespace") != test.wantNS || query.Get("region") != "east" {
				t.Errorf("write query = %v, want namespace %s and region east", query, test.wantNS)
			}
			if redirect, _ := url.Parse(response.Header().Get(HXRedirect)); redirect == nil || redirect.Query().Get("region") != "east" {
				t.Errorf("HX-Redirect %q lost the region", response.Header().Get(HXRedirect))
			}
		})
	}
}

// A minimum with no maximum is valid: an empty maximum means no upper limit.
func TestHostVolumeCreateFormAcceptsAMinimumWithoutAMaximum(t *testing.T) {
	backend := hvActionBackend()
	form := hvCreateForm("review")
	form.Set("capacity_max", "")
	response := hvPost(t, hvTestHandler(t, backend), hvBase+"/create?namespace=team", form, "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	body := response.Body.String()
	if strings.Contains(body, "Minimum capacity must not exceed the maximum") {
		t.Errorf("a minimum without a maximum was refused: %s", body)
	}
	assertContainsAll(t, body, "Review", "Confirm and create")
	if len(backend.writes) != 0 {
		t.Fatalf("review wrote to the API: %+v", backend.writes)
	}
}

func TestHostVolumeCreateConfirmSendsAMinimumWithoutAMaximum(t *testing.T) {
	backend := hvActionBackend()
	form := hvCreateForm("confirm")
	form.Set("capacity_max", "")
	response := hvPost(t, hvTestHandler(t, backend), hvBase+"/create?namespace=team", form, "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	var request api.HostVolumeCreateRequest
	if err := json.Unmarshal([]byte(hvOnlyWrite(t, backend).Body), &request); err != nil || request.Volume == nil {
		t.Fatalf("body: %v", err)
	}
	if request.Volume.RequestedCapacityMinBytes != hvGiB || request.Volume.RequestedCapacityMaxBytes != 0 {
		t.Errorf("capacity = %d..%d", request.Volume.RequestedCapacityMinBytes, request.Volume.RequestedCapacityMaxBytes)
	}
}

func TestHostVolumeFormDoesNotSayAMaximumIsRequired(t *testing.T) {
	handler := hvTestHandler(t, hvActionBackend())
	for _, path := range []string{"/create", "/register"} {
		body := hvServeMethod(t, handler, http.MethodGet, hvBase+path+"?namespace=team", false, "", http.StatusOK)
		assertContainsAll(t, body, "Maximum capacity")
		if strings.Contains(body, "Required when a minimum is set") {
			t.Errorf("%s still says a maximum is required", path)
		}
	}
}
