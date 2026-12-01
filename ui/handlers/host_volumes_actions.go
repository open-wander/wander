// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dustin/go-humanize"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/components"
	"github.com/open-wander/wander/ui/templates/layouts"
	"github.com/open-wander/wander/ui/templates/pages/hostvolumes"
	"github.com/open-wander/wander/ui/templates/partials/hostvolumespartials"
)

// Steps of the create, register and edit forms. Only an explicit "confirm"
// writes; anything else, a missing step included, stops at the review.
const (
	hostVolumeStepForm    = "form"
	hostVolumeStepReview  = "review"
	hostVolumeStepConfirm = "confirm"

	hostVolumeType = "host"
)

type hostVolumeRoute struct {
	methods []string
	serve   http.HandlerFunc
}

func (r hostVolumeRoute) allows(method string) bool { return slices.Contains(r.methods, method) }

// route maps the path below /ui/host-volumes to its handler. Every segment is
// path-unescaped and must be non-empty and free of "/".
func (h *HostVolumesHandler) route(rest string) (hostVolumeRoute, bool) {
	if rest == "" {
		return hostVolumeRoute{[]string{http.MethodGet}, h.List}, true
	}
	segments := strings.Split(rest, "/")
	for i, segment := range segments {
		unescaped, err := url.PathUnescape(segment)
		if err != nil || unescaped == "" || strings.Contains(unescaped, "/") {
			return hostVolumeRoute{}, false
		}
		segments[i] = unescaped
	}
	get := []string{http.MethodGet}
	post := []string{http.MethodPost}
	getPost := []string{http.MethodGet, http.MethodPost}
	switch {
	case len(segments) == 1 && segments[0] == "create":
		return hostVolumeRoute{getPost, func(w http.ResponseWriter, r *http.Request) { h.NewVolumeForm(w, r, hostvolumespartials.ModeCreate) }}, true
	case len(segments) == 1 && segments[0] == "register":
		return hostVolumeRoute{getPost, func(w http.ResponseWriter, r *http.Request) { h.NewVolumeForm(w, r, hostvolumespartials.ModeRegister) }}, true
	case len(segments) == 1:
		return hostVolumeRoute{get, func(w http.ResponseWriter, r *http.Request) { h.Detail(w, r, segments[0]) }}, true
	case len(segments) == 2 && segments[1] == "edit":
		return hostVolumeRoute{getPost, func(w http.ResponseWriter, r *http.Request) { h.EditForm(w, r, segments[0]) }}, true
	case len(segments) == 2 && segments[1] == "delete":
		return hostVolumeRoute{post, func(w http.ResponseWriter, r *http.Request) { h.Remove(w, r, segments[0]) }}, true
	case len(segments) == 4 && segments[1] == "claims" && segments[3] == "delete":
		return hostVolumeRoute{post, func(w http.ResponseWriter, r *http.Request) { h.DeleteClaim(w, r, segments[0], segments[2]) }}, true
	}
	return hostVolumeRoute{}, false
}

// hostVolumeWriteAllowed is the cross-site defence of the write routes. The
// token cookie is SameSite=Strict, but with ACLs disabled no token is needed,
// so a foreign page could otherwise post a form. A request is accepted only
// when the browser did not mark it cross-site and it is either an htmx request
// (a custom header, which a foreign page cannot send without a failed CORS
// preflight), marked same-origin by the browser, or carries an Origin that
// names this host. The browser's same-origin mark is trusted over Origin
// because a reverse proxy may rewrite Host.
func hostVolumeWriteAllowed(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site":
		return false
	case "same-origin":
		return true
	}
	if IsHTMXRequest(r) {
		return true
	}
	origin, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && origin.Host != "" && origin.Host == r.Host
}

// hostVolumeAllowed reports whether the session holds a capability. Without
// permissions in the context the controls stay visible: only the server can say.
func hostVolumeAllowed(r *http.Request, check func(*UserPermissions) bool) bool {
	perms := GetPermissionsFromRequest(r)
	return perms == nil || check(perms)
}

// setHostVolumeActionFlags decides which actions the detail page offers.
// Edit needs a ready volume and the capability for its origin; delete and
// deregister follow the origin; an unknown origin offers no destructive action.
func setHostVolumeActionFlags(r *http.Request, detail *hostvolumespartials.VolumeDetail, namespace string) {
	var originCheck func(*UserPermissions) bool
	switch api.HostVolumeOrigin(detail.Origin) {
	case api.HostVolumeOriginPluginCreated:
		originCheck = func(p *UserPermissions) bool { return p.CanCreateHostVolume(namespace) }
	case api.HostVolumeOriginRegistered:
		originCheck = func(p *UserPermissions) bool { return p.CanRegisterHostVolume(namespace) }
	}
	if originCheck != nil {
		detail.CanEdit = detail.State == string(api.HostVolumeStateReady) && hostVolumeAllowed(r, originCheck)
		detail.CanDelete = hostVolumeAllowed(r, func(p *UserPermissions) bool { return p.CanDeleteHostVolume(namespace) })
	}
	detail.CanDeleteClaims = hostVolumeAllowed(r, func(p *UserPermissions) bool { return p.CanWriteHostVolume(namespace) })
}

// hostVolumeWriteOptions pins a write to the namespace of the volume or claim.
// The request client carries the page namespace, which may be the wildcard or
// another namespace, and the server refuses a mismatch.
func hostVolumeWriteOptions(r *http.Request, namespace string) *api.WriteOptions {
	return &api.WriteOptions{Namespace: namespace, Region: GetRegionFromRequest(r), AuthToken: GetTokenFromRequest(r)}
}

// hostVolumeWriteFailure turns an API error into the status and message shown
// to the user. The text of a 400, 409 or plugin error is the server's own and
// is escaped by the template; the UI adds only fixed words, never the host
// path or the parameters.
func (h *HostVolumesHandler) hostVolumeWriteFailure(err error, capability, namespace string) (int, hostvolumespartials.FormBanner) {
	var responseErr api.UnexpectedResponseError
	if !errors.As(err, &responseErr) {
		h.handler.logger.Error("host volume write failed", "error", err)
		return http.StatusUnprocessableEntity, hostvolumespartials.FormBanner{
			Kind: "error", Title: "The cluster could not be reached", Message: "Wander could not reach the cluster. Try again in a moment.",
		}
	}
	body := strings.TrimSpace(responseErr.Body())
	switch status := responseErr.StatusCode(); {
	case status == http.StatusForbidden:
		return http.StatusForbidden, forbiddenBanner(capability, namespace)
	case status == http.StatusNotFound:
		return http.StatusNotFound, hostvolumespartials.FormBanner{Kind: "error", Title: "Not found", Message: "The dynamic host volume was not found."}
	case status == http.StatusBadRequest || status == http.StatusConflict:
		return http.StatusUnprocessableEntity, hostvolumespartials.FormBanner{
			Kind: "error", Title: "The cluster refused the request", Message: firstNonEmpty(body, responseErr.StatusText()),
		}
	default:
		h.handler.logger.Error("host volume write failed", "status", status)
		return http.StatusUnprocessableEntity, hostvolumespartials.FormBanner{
			Kind: "error", Title: "The request failed", Message: "The plugin or the cluster reported an error: " + firstNonEmpty(body, responseErr.StatusText()),
		}
	}
}

func forbiddenBanner(capability, namespace string) hostvolumespartials.FormBanner {
	return hostvolumespartials.FormBanner{
		Kind: "forbidden", Title: "Access denied",
		Message: "You do not have the " + capability + " capability in namespace " + namespace + ".",
	}
}

// singleNamespace returns the page namespace, refusing the wildcard: one
// volume or claim lives in exactly one namespace.
func singleNamespace(r *http.Request) (string, bool) {
	namespace := GetNamespaceFromRequest(r)
	return namespace, namespace != allNamespaces
}

var errHostVolumeWildcard = hostvolumespartials.FormBanner{
	Kind: "error", Title: "Choose a namespace",
	Message: "Changing a dynamic host volume needs a single namespace. Open the volume from the list or add a namespace to the address.",
}

// renderHostVolumeBanner answers a write that cannot continue. With props it
// re-renders the form around the message; without, it answers the dialog.
func (h *HostVolumesHandler) renderHostVolumeBanner(w http.ResponseWriter, r *http.Request, status int, banner hostvolumespartials.FormBanner, props *hostvolumespartials.FormProps) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if props != nil {
		props.Banner = &banner
		h.renderFormBody(w, r, *props)
		return
	}
	if err := hostvolumespartials.ActionResult(banner).Render(r.Context(), w); err != nil {
		h.handler.logger.Error("failed to render host volume action result", "error", err)
	}
}

// renderFormBody writes the swap target for htmx and the full page otherwise.
func (h *HostVolumesHandler) renderFormBody(w http.ResponseWriter, r *http.Request, props hostvolumespartials.FormProps) {
	var err error
	if IsHTMXFromRequest(r) {
		err = hostvolumespartials.VolumeForm(props).Render(r.Context(), w)
	} else {
		err = hostvolumes.Form(h.formLayout(r, props), props).Render(r.Context(), w)
	}
	if err != nil {
		h.handler.logger.Error("failed to render host volume form", "error", err)
	}
}

func (h *HostVolumesHandler) formLayout(r *http.Request, props hostvolumespartials.FormProps) layouts.PageLayoutProps {
	title := map[string]string{
		hostvolumespartials.ModeCreate:   "Create dynamic host volume",
		hostvolumespartials.ModeRegister: "Register dynamic host volume",
		hostvolumespartials.ModeEdit:     "Edit dynamic host volume",
	}[props.Mode]
	return h.handler.BaseLayoutProps(r, title+" - Wander", title, hostVolumesPath, []components.Breadcrumb{
		{Label: "Home", URL: "/ui/"},
		{Label: "Storage", URL: ""},
		{Label: "Host volumes", URL: hostVolumesPath},
		{Label: title, URL: ""},
	})
}

// renderFormPage answers a GET with the page, or its content for boosted htmx
// navigation.
func (h *HostVolumesHandler) renderFormPage(w http.ResponseWriter, r *http.Request, props hostvolumespartials.FormProps) {
	if err := Render(w, r, hostvolumes.Form(h.formLayout(r, props), props), hostvolumespartials.FormContent(props)); err != nil {
		h.handler.logger.Error("failed to render host volume form page", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// redirectAfterWrite tells htmx where to go once a write succeeded.
func redirectAfterWrite(w http.ResponseWriter, r *http.Request, path, namespace string) {
	w.Header().Set(HXRedirect, scopedUIURL(path, namespace, GetRegionFromRequest(r)))
	w.WriteHeader(http.StatusOK)
}

// NewVolumeForm serves the create and register forms.
func (h *HostVolumesHandler) NewVolumeForm(w http.ResponseWriter, r *http.Request, mode string) {
	capability, check := hostVolumeModeCapability(mode)
	props := hostvolumespartials.FormProps{
		Mode:      mode,
		Action:    hostVolumesPath + "/" + mode + queryOf(r),
		CancelURL: scopedUIURL(hostVolumesPath, GetNamespaceFromRequest(r), GetRegionFromRequest(r)),
	}

	if r.Method == http.MethodGet {
		namespace := GetNamespaceFromRequest(r)
		if namespace != allNamespaces && !hostVolumeAllowed(r, func(p *UserPermissions) bool { return check(p, namespace) }) {
			h.renderHostVolumeForbiddenFor(w, r, "You do not have permission to "+mode+" dynamic host volumes", capability, namespace)
			return
		}
		if namespace != allNamespaces {
			props.Values.Namespace = namespace
		}
		props.Values.Capabilities = []hostvolumespartials.Capability{{AttachmentMode: "file-system", AccessMode: "single-node-writer"}}
		h.renderFormPage(w, r, props)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form data", http.StatusBadRequest)
		return
	}
	props.Values = readHostVolumeForm(r)
	namespace := props.Values.Namespace

	if r.PostFormValue("step") == hostVolumeStepForm {
		h.renderFormStatus(w, r, http.StatusOK, props)
		return
	}
	if namespace != "" && namespace != allNamespaces && !hostVolumeAllowed(r, func(p *UserPermissions) bool { return check(p, namespace) }) {
		h.renderHostVolumeBanner(w, r, http.StatusForbidden, forbiddenBanner(capability, namespace), &props)
		return
	}
	input, problems := validateHostVolumeForm(mode, props.Values)
	if len(problems) > 0 {
		setProblems(&props, problems)
		h.renderFormStatus(w, r, http.StatusUnprocessableEntity, props)
		return
	}
	if r.PostFormValue("step") != hostVolumeStepConfirm {
		props.Review = true
		h.renderFormStatus(w, r, http.StatusOK, props)
		return
	}

	client := h.handler.NomadClientForRequest(r)
	if client == nil {
		h.renderHostVolumeBanner(w, r, http.StatusUnprocessableEntity, hostvolumespartials.FormBanner{
			Kind: "error", Title: "The cluster could not be reached", Message: "Wander could not reach the cluster.",
		}, &props)
		return
	}
	volume := input.volume(props.Values, "")
	volume.Type = hostVolumeType
	options := hostVolumeWriteOptions(r, namespace)
	var (
		created *api.HostVolume
		err     error
	)
	if mode == hostvolumespartials.ModeRegister {
		volume.PluginID, volume.NodePool = "", ""
		var response *api.HostVolumeWriteResponse
		response, _, err = client.HostVolumes().Register(&api.HostVolumeRegisterRequest{Volume: volume}, options)
		if response != nil {
			created = response.Volume
		}
	} else {
		volume.HostPath = ""
		var response *api.HostVolumeWriteResponse
		response, _, err = client.HostVolumes().Create(&api.HostVolumeCreateRequest{Volume: volume}, options)
		if response != nil {
			created = response.Volume
		}
	}
	if err != nil {
		status, banner := h.hostVolumeWriteFailure(err, capability, namespace)
		h.renderHostVolumeBanner(w, r, status, banner, &props)
		return
	}
	h.redirectToVolume(w, r, created, namespace)
}

func (h *HostVolumesHandler) redirectToVolume(w http.ResponseWriter, r *http.Request, volume *api.HostVolume, namespace string) {
	if volume == nil || volume.ID == "" {
		redirectAfterWrite(w, r, hostVolumesPath, namespace)
		return
	}
	redirectAfterWrite(w, r, hostVolumesPath+"/"+url.PathEscape(volume.ID), firstNonEmpty(volume.Namespace, namespace))
}

// EditForm serves the update form of one volume. Only the fields the server
// updates are editable; the rest are read from the stored volume on every
// request, never from the form.
func (h *HostVolumesHandler) EditForm(w http.ResponseWriter, r *http.Request, volumeID string) {
	namespace, single := singleNamespace(r)
	if !single {
		if r.Method == http.MethodGet {
			h.handler.RenderNotFound(w, r, NotFoundError{Message: errHostVolumeWildcard.Message, RequestPath: r.URL.Path})
			return
		}
		h.renderHostVolumeBanner(w, r, http.StatusUnprocessableEntity, errHostVolumeWildcard, nil)
		return
	}
	get := r.Method == http.MethodGet
	if get && !hostVolumeAllowed(r, func(p *UserPermissions) bool { return p.CanReadHostVolume(namespace) }) {
		h.renderHostVolumeForbidden(w, r, "You do not have permission to view this dynamic host volume", namespace)
		return
	}
	client := h.handler.NomadClientForRequest(r)
	if client == nil {
		h.renderHostVolumeDetailError(w, r, volumeID, namespace, errNomadClientUnavailable)
		return
	}
	stored, _, err := client.HostVolumes().Info(volumeID, hostVolumeQueryOptions(r, namespace))
	if err != nil {
		if get {
			h.renderHostVolumeDetailError(w, r, volumeID, namespace, err)
			return
		}
		status, banner := h.hostVolumeWriteFailure(err, hostVolumeCapability, namespace)
		h.renderHostVolumeBanner(w, r, status, banner, nil)
		return
	}
	volumeNamespace := firstNonEmpty(stored.Namespace, namespace)

	var capability string
	var check func(*UserPermissions, string) bool
	switch stored.Origin {
	case api.HostVolumeOriginPluginCreated:
		capability, check = hostVolumeModeCapability(hostvolumespartials.ModeCreate)
	case api.HostVolumeOriginRegistered:
		capability, check = hostVolumeModeCapability(hostvolumespartials.ModeRegister)
	default:
		h.renderHostVolumeBanner(w, r, http.StatusUnprocessableEntity, unknownOriginBanner, nil)
		return
	}

	props := hostvolumespartials.FormProps{
		Mode:      hostvolumespartials.ModeEdit,
		Action:    scopedUIURL(hostVolumesPath+"/"+url.PathEscape(volumeID)+"/edit", volumeNamespace, GetRegionFromRequest(r)),
		CancelURL: scopedUIURL(hostVolumesPath+"/"+url.PathEscape(volumeID), volumeNamespace, GetRegionFromRequest(r)),
		Fixed: hostvolumespartials.FixedValues{
			ID: stored.ID, Name: stored.Name, Namespace: volumeNamespace, Type: stored.Type, Origin: string(stored.Origin),
			NodeID: stored.NodeID, NodePool: stored.NodePool, PluginID: stored.PluginID, HostPath: stored.HostPath,
		},
	}
	allowed := hostVolumeAllowed(r, func(p *UserPermissions) bool { return check(p, volumeNamespace) })

	if get {
		if !allowed {
			h.renderHostVolumeForbiddenFor(w, r, "You do not have permission to edit this dynamic host volume", capability, volumeNamespace)
			return
		}
		props.Values = hostVolumeFormValues(stored)
		h.renderFormPage(w, r, props)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form data", http.StatusBadRequest)
		return
	}
	props.Values = readHostVolumeForm(r)
	if r.PostFormValue("step") == hostVolumeStepForm {
		h.renderFormStatus(w, r, http.StatusOK, props)
		return
	}
	if !allowed {
		h.renderHostVolumeBanner(w, r, http.StatusForbidden, forbiddenBanner(capability, volumeNamespace), &props)
		return
	}
	input, problems := validateHostVolumeForm(hostvolumespartials.ModeEdit, props.Values)
	if len(problems) > 0 {
		setProblems(&props, problems)
		h.renderFormStatus(w, r, http.StatusUnprocessableEntity, props)
		return
	}
	if r.PostFormValue("step") != hostVolumeStepConfirm {
		props.Review = true
		h.renderFormStatus(w, r, http.StatusOK, props)
		return
	}

	// The update replaces constraints, parameters and capabilities as a whole,
	// and treats an empty name or plugin as a change, so the identity comes
	// from the stored volume exactly as read.
	volume := input.volume(props.Values, stored.ID)
	volume.Name, volume.Namespace, volume.Type = stored.Name, volumeNamespace, firstNonEmpty(stored.Type, hostVolumeType)
	volume.NodeID, volume.NodePool, volume.PluginID, volume.HostPath = stored.NodeID, stored.NodePool, stored.PluginID, stored.HostPath
	options := hostVolumeWriteOptions(r, volumeNamespace)
	if stored.Origin == api.HostVolumeOriginRegistered {
		_, _, err = client.HostVolumes().Register(&api.HostVolumeRegisterRequest{Volume: volume}, options)
	} else {
		_, _, err = client.HostVolumes().Create(&api.HostVolumeCreateRequest{Volume: volume}, options)
	}
	if err != nil {
		status, banner := h.hostVolumeWriteFailure(err, capability, volumeNamespace)
		h.renderHostVolumeBanner(w, r, status, banner, &props)
		return
	}
	redirectAfterWrite(w, r, hostVolumesPath+"/"+url.PathEscape(stored.ID), volumeNamespace)
}

var unknownOriginBanner = hostvolumespartials.FormBanner{
	Kind: "error", Title: "Origin not reported",
	Message: "The volume does not report whether a plugin created it or it was registered, so Wander offers no change or removal for it.",
}

// Remove deletes a plugin-created volume or deregisters a registered one. The
// choice is made from the stored volume read here, never from the form: the
// server refuses the wrong call. Force is not offered.
func (h *HostVolumesHandler) Remove(w http.ResponseWriter, r *http.Request, volumeID string) {
	namespace, single := singleNamespace(r)
	if !single {
		h.renderHostVolumeBanner(w, r, http.StatusUnprocessableEntity, errHostVolumeWildcard, nil)
		return
	}
	const capability = "host-volume-delete"
	if !hostVolumeAllowed(r, func(p *UserPermissions) bool { return p.CanDeleteHostVolume(namespace) }) {
		h.renderHostVolumeBanner(w, r, http.StatusForbidden, forbiddenBanner(capability, namespace), nil)
		return
	}
	client := h.handler.NomadClientForRequest(r)
	if client == nil {
		h.renderHostVolumeBanner(w, r, http.StatusUnprocessableEntity, hostvolumespartials.FormBanner{
			Kind: "error", Title: "The cluster could not be reached", Message: "Wander could not reach the cluster.",
		}, nil)
		return
	}
	stored, _, err := client.HostVolumes().Info(volumeID, hostVolumeQueryOptions(r, namespace))
	if err != nil {
		status, banner := h.hostVolumeWriteFailure(err, hostVolumeCapability, namespace)
		h.renderHostVolumeBanner(w, r, status, banner, nil)
		return
	}
	volumeNamespace := firstNonEmpty(stored.Namespace, namespace)
	options := hostVolumeWriteOptions(r, volumeNamespace)
	switch stored.Origin {
	case api.HostVolumeOriginPluginCreated:
		_, err = client.HostVolumes().Delete(stored.ID, false, options)
	case api.HostVolumeOriginRegistered:
		_, err = client.HostVolumes().Deregister(stored.ID, false, options)
	default:
		h.renderHostVolumeBanner(w, r, http.StatusUnprocessableEntity, unknownOriginBanner, nil)
		return
	}
	if err != nil {
		status, banner := h.hostVolumeWriteFailure(err, capability, volumeNamespace)
		h.renderHostVolumeBanner(w, r, status, banner, nil)
		return
	}
	redirectAfterWrite(w, r, hostVolumesPath, volumeNamespace)
}

// DeleteClaim removes one sticky claim after checking that it belongs to the
// volume in the address.
func (h *HostVolumesHandler) DeleteClaim(w http.ResponseWriter, r *http.Request, volumeID, claimID string) {
	namespace, single := singleNamespace(r)
	if !single {
		h.renderHostVolumeBanner(w, r, http.StatusUnprocessableEntity, errHostVolumeWildcard, nil)
		return
	}
	const capability = "host-volume-write"
	if !hostVolumeAllowed(r, func(p *UserPermissions) bool { return p.CanWriteHostVolume(namespace) }) {
		h.renderHostVolumeBanner(w, r, http.StatusForbidden, forbiddenBanner(capability, namespace), nil)
		return
	}
	client := h.handler.NomadClientForRequest(r)
	if client == nil {
		h.renderHostVolumeBanner(w, r, http.StatusUnprocessableEntity, hostvolumespartials.FormBanner{
			Kind: "error", Title: "The cluster could not be reached", Message: "Wander could not reach the cluster.",
		}, nil)
		return
	}
	stored, _, err := client.HostVolumes().Info(volumeID, hostVolumeQueryOptions(r, namespace))
	if err != nil {
		status, banner := h.hostVolumeWriteFailure(err, hostVolumeCapability, namespace)
		h.renderHostVolumeBanner(w, r, status, banner, nil)
		return
	}
	volumeNamespace := firstNonEmpty(stored.Namespace, namespace)
	claims, _, err := client.HostVolumes().ListClaims(
		&api.HostVolumeClaimListRequest{VolumeName: stored.Name},
		hostVolumeQueryOptions(r, volumeNamespace),
	)
	if err != nil {
		status, banner := h.hostVolumeWriteFailure(err, hostVolumeCapability, volumeNamespace)
		h.renderHostVolumeBanner(w, r, status, banner, nil)
		return
	}
	// The claim filter matches by name, which repeats across nodes, so the
	// claim must match this volume's ID and namespace exactly.
	found := false
	for _, claim := range claims {
		if claim != nil && claim.ID == claimID && claim.VolumeID == stored.ID && claim.Namespace == volumeNamespace {
			found = true
			break
		}
	}
	if !found {
		h.renderHostVolumeBanner(w, r, http.StatusNotFound, hostvolumespartials.FormBanner{
			Kind: "error", Title: "Not found", Message: "The claim was not found on this volume. It may already have been removed.",
		}, nil)
		return
	}
	if _, err := client.HostVolumes().DeleteClaim(claimID, hostVolumeWriteOptions(r, volumeNamespace)); err != nil {
		status, banner := h.hostVolumeWriteFailure(err, capability, volumeNamespace)
		h.renderHostVolumeBanner(w, r, status, banner, nil)
		return
	}
	redirectAfterWrite(w, r, hostVolumesPath+"/"+url.PathEscape(stored.ID), volumeNamespace)
}

func (h *HostVolumesHandler) renderFormStatus(w http.ResponseWriter, r *http.Request, status int, props hostvolumespartials.FormProps) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	h.renderFormBody(w, r, props)
}

func queryOf(r *http.Request) string {
	if r.URL.RawQuery == "" {
		return ""
	}
	return "?" + r.URL.RawQuery
}

// hostVolumeModeCapability names the capability a create or register needs.
func hostVolumeModeCapability(mode string) (string, func(*UserPermissions, string) bool) {
	if mode == hostvolumespartials.ModeRegister {
		return "host-volume-register", (*UserPermissions).CanRegisterHostVolume
	}
	return "host-volume-create", (*UserPermissions).CanCreateHostVolume
}

// readHostVolumeForm reads the posted fields. Rows that are entirely empty are
// dropped; a half-filled row is kept so validation can name it.
func readHostVolumeForm(r *http.Request) hostvolumespartials.FormValues {
	form := r.PostForm
	values := hostvolumespartials.FormValues{
		Name: strings.TrimSpace(form.Get("name")), Namespace: strings.TrimSpace(form.Get("namespace")),
		PluginID: strings.TrimSpace(form.Get("plugin_id")), NodeID: strings.TrimSpace(form.Get("node_id")),
		NodePool: strings.TrimSpace(form.Get("node_pool")),
		// The path is kept as typed apart from surrounding space; a NUL is
		// reported by the validation, not removed.
		HostPath:    strings.TrimSpace(form.Get("host_path")),
		CapacityMin: strings.TrimSpace(form.Get("capacity_min")), CapacityMax: strings.TrimSpace(form.Get("capacity_max")),
	}
	for _, row := range zipRows(form["cap_attachment"], form["cap_access"]) {
		if row[0] != "" || row[1] != "" {
			values.Capabilities = append(values.Capabilities, hostvolumespartials.Capability{AttachmentMode: row[0], AccessMode: row[1]})
		}
	}
	lengths := max(len(form["con_ltarget"]), len(form["con_operand"]), len(form["con_rtarget"]))
	for i := 0; i < lengths; i++ {
		row := hostvolumespartials.Constraint{LTarget: rowValue(form["con_ltarget"], i), Operand: rowValue(form["con_operand"], i), RTarget: rawValue(form["con_rtarget"], i)}
		if row != (hostvolumespartials.Constraint{}) {
			values.Constraints = append(values.Constraints, row)
		}
	}
	for i := 0; i < max(len(form["param_key"]), len(form["param_value"])); i++ {
		// A parameter value is kept exactly; only the key is trimmed.
		key, value := rowValue(form["param_key"], i), rawValue(form["param_value"], i)
		if key != "" || value != "" {
			values.Parameters = append(values.Parameters, hostvolumespartials.Parameter{Key: key, Value: value})
		}
	}
	return values
}

func rowValue(values []string, i int) string {
	if i < len(values) {
		return strings.TrimSpace(values[i])
	}
	return ""
}

func rawValue(values []string, i int) string {
	if i < len(values) {
		return values[i]
	}
	return ""
}

func zipRows(first, second []string) [][2]string {
	rows := make([][2]string, max(len(first), len(second)))
	for i := range rows {
		rows[i] = [2]string{rowValue(first, i), rowValue(second, i)}
	}
	return rows
}

// hostVolumeFormValues pre-fills the edit form from the stored volume. The
// whole of every replaced field is carried so a save does not wipe it.
func hostVolumeFormValues(volume *api.HostVolume) hostvolumespartials.FormValues {
	detail := hostVolumeDetail(volume)
	values := hostvolumespartials.FormValues{
		CapacityMin:  capacityInput(volume.RequestedCapacityMinBytes),
		CapacityMax:  capacityInput(volume.RequestedCapacityMaxBytes),
		Capabilities: detail.Capabilities,
		Constraints:  detail.Constraints,
		Parameters:   detail.Parameters,
	}
	return values
}

// capacityInput prints a byte count so that ParseBytes reads it back exactly:
// whole binary units use their name, anything else stays a plain number.
func capacityInput(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	for _, unit := range []struct {
		size int64
		name string
	}{{1 << 40, "TiB"}, {1 << 30, "GiB"}, {1 << 20, "MiB"}, {1 << 10, "KiB"}} {
		if bytes%unit.size == 0 {
			return strconv.FormatInt(bytes/unit.size, 10) + " " + unit.name
		}
	}
	return strconv.FormatInt(bytes, 10)
}

// hostVolumeInput holds what validation parsed from the text values.
type hostVolumeInput struct {
	minBytes, maxBytes int64
	capabilities       []*api.HostVolumeCapability
	constraints        []*api.Constraint
	parameters         map[string]string
}

// volume builds the request volume from the posted fields.
func (in hostVolumeInput) volume(values hostvolumespartials.FormValues, id string) *api.HostVolume {
	return &api.HostVolume{
		ID: id, Name: values.Name, Namespace: values.Namespace, PluginID: values.PluginID, NodeID: values.NodeID,
		NodePool: values.NodePool, HostPath: values.HostPath,
		RequestedCapacityMinBytes: in.minBytes, RequestedCapacityMaxBytes: in.maxBytes,
		RequestedCapabilities: in.capabilities, Constraints: in.constraints, Parameters: in.parameters,
	}
}

func parseCapacity(text string) (int64, error) {
	if text == "" {
		return 0, nil
	}
	parsed, err := humanize.ParseBytes(text)
	if err != nil || parsed > math.MaxInt64 {
		return 0, errors.New("unreadable size")
	}
	return int64(parsed), nil
}

// validateHostVolumeForm mirrors the server's rules so a mistake is reported
// next to its field before the review step. The server stays authoritative.
func validateHostVolumeForm(mode string, v hostvolumespartials.FormValues) (hostVolumeInput, []hostvolumespartials.FormProblem) {
	var input hostVolumeInput
	var problems []hostvolumespartials.FormProblem
	problem := func(field, anchor, message string) {
		problems = append(problems, hostvolumespartials.FormProblem{Field: field, Anchor: anchor, Message: message})
	}

	if mode != hostvolumespartials.ModeEdit {
		if v.Name == "" {
			problem("name", "hv-name", "Name is required")
		}
		switch v.Namespace {
		case "":
			problem("namespace", "hv-namespace", "Namespace is required")
		case allNamespaces:
			problem("namespace", "hv-namespace", "Choose one namespace; the wildcard is not allowed")
		}
		if mode == hostvolumespartials.ModeCreate && v.PluginID == "" {
			problem("plugin_id", "hv-plugin_id", "Plugin ID is required")
		}
		if mode == hostvolumespartials.ModeRegister {
			if v.NodeID == "" {
				problem("node_id", "hv-node_id", "Node ID is required")
			}
			switch {
			case v.HostPath == "":
				problem("host_path", "hv-host_path", "Host path is required")
			case strings.ContainsRune(v.HostPath, 0):
				problem("host_path", "hv-host_path", "Host path must not contain a NUL character")
			case !filepath.IsAbs(v.HostPath):
				problem("host_path", "hv-host_path", "Host path must be an absolute path")
			}
		}
	}

	var minErr, maxErr error
	input.minBytes, minErr = parseCapacity(v.CapacityMin)
	input.maxBytes, maxErr = parseCapacity(v.CapacityMax)
	if minErr != nil {
		problem("capacity_min", "hv-capacity_min", "Enter a size such as 512 MiB or 2 GiB")
	}
	if maxErr != nil {
		problem("capacity_max", "hv-capacity_max", "Enter a size such as 512 MiB or 2 GiB")
	}
	// An empty or zero maximum means no upper limit, so a minimum is compared
	// only with a maximum that is set.
	if minErr == nil && maxErr == nil && input.maxBytes != 0 && input.minBytes > input.maxBytes {
		problem("capacity_max", "hv-capacity_max", "Minimum capacity must not exceed the maximum")
	}

	if len(v.Capabilities) == 0 {
		problem("capabilities", "hv-cap-attachment-0", "Add at least one capability")
	}
	for i, row := range v.Capabilities {
		anchor := "hv-cap-access-" + strconv.Itoa(i)
		switch {
		case row.AttachmentMode == "" || row.AccessMode == "":
			problem("cap_access", anchor, "Choose both an attachment mode and an access mode")
		case row.AttachmentMode != string(api.HostVolumeAttachmentModeFilesystem) || !isHostVolumeAccessMode(row.AccessMode):
			problem("cap_access", anchor, "Choose a listed attachment mode and access mode")
		default:
			input.capabilities = append(input.capabilities, &api.HostVolumeCapability{
				AttachmentMode: api.HostVolumeAttachmentMode(row.AttachmentMode), AccessMode: api.HostVolumeAccessMode(row.AccessMode),
			})
		}
	}

	for _, row := range v.Constraints {
		input.constraints = append(input.constraints, &api.Constraint{LTarget: row.LTarget, Operand: row.Operand, RTarget: row.RTarget})
	}

	seen := map[string]bool{}
	for i, row := range v.Parameters {
		anchor := "hv-param-key-" + strconv.Itoa(i)
		switch {
		case row.Key == "":
			problem("param_key", anchor, "Parameter keys must not be empty")
		case seen[row.Key]:
			problem("param_key", anchor, "Parameter keys must be unique")
		default:
			seen[row.Key] = true
			if input.parameters == nil {
				input.parameters = map[string]string{}
			}
			input.parameters[row.Key] = row.Value
		}
	}
	return input, problems
}

func isHostVolumeAccessMode(mode string) bool {
	switch api.HostVolumeAccessMode(mode) {
	case api.HostVolumeAccessModeSingleNodeReader, api.HostVolumeAccessModeSingleNodeWriter,
		api.HostVolumeAccessModeSingleNodeSingleWriter, api.HostVolumeAccessModeSingleNodeMultiWriter:
		return true
	}
	return false
}

// setProblems records the problems and keeps the first message of each field.
func setProblems(props *hostvolumespartials.FormProps, problems []hostvolumespartials.FormProblem) {
	props.Problems = problems
	props.Errors = map[string]string{}
	for _, p := range problems {
		if _, ok := props.Errors[p.Field]; !ok {
			props.Errors[p.Field] = p.Message
		}
	}
}
