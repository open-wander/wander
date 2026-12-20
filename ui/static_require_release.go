//go:build ui && release

package uihtmx

import _ "embed"

// requiredStylesheet makes a release build with the UI fail to compile when
// the generated Tailwind stylesheet is missing. The file is gitignored and
// built by `make -C ui build-css`; without this, `all:static` embeds nothing
// for it and the UI ships unstyled, which happened on hand-built binaries.
//
//go:embed static/css/output.css
var requiredStylesheet []byte
