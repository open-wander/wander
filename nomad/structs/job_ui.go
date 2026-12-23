// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/go-multierror"
)

// Limits of the job ui block. They are measured in bytes and keep a single job
// from carrying an unbounded amount of presentation data in Raft.
const (
	JobUIMaxDescriptionBytes = 65536
	JobUIMaxLinks            = 20
	JobUIMaxLabelBytes       = 256
	JobUIMaxURLBytes         = 2048
)

// JobUIConfig holds the presentation data a job offers to the web UI.
type JobUIConfig struct {
	Description string
	Links       []*JobUILink `codec:"Links" json:"Links"`
}

// JobUILink is a labelled link shown with a job.
type JobUILink struct {
	Label string
	URL   string `codec:"Url" json:"Url" filter_list:"-"`
}

// Copy returns a deep copy of the config.
func (c *JobUIConfig) Copy() *JobUIConfig {
	if c == nil {
		return nil
	}
	nc := *c
	if c.Links != nil {
		nc.Links = make([]*JobUILink, len(c.Links))
		for i, l := range c.Links {
			if l != nil {
				nl := *l
				nc.Links[i] = &nl
			}
		}
	}
	return &nc
}

// Validate checks the limits and that every link is an absolute http or https
// URL. The scheme allowlist keeps javascript: and data: links out of the UI.
// Link indexes in error paths start at zero.
func (c *JobUIConfig) Validate() error {
	if c == nil {
		return nil
	}
	// The message is returned to API clients as a 400 body, so it is one line
	// rather than the multierror bullet list.
	mErr := multierror.Error{ErrorFormat: joinUIErrors}
	add := func(format string, args ...any) {
		mErr.Errors = append(mErr.Errors, fmt.Errorf(format, args...))
	}

	if len(c.Description) > JobUIMaxDescriptionBytes {
		add("ui.description is %d bytes, the limit is %d", len(c.Description), JobUIMaxDescriptionBytes)
	}
	if len(c.Links) > JobUIMaxLinks {
		add("ui.link has %d entries, the limit is %d", len(c.Links), JobUIMaxLinks)
	}

	for i, l := range c.Links {
		if l == nil {
			add("ui.link[%d]: missing", i)
			continue
		}
		switch {
		case l.Label == "":
			add("ui.link[%d].label must not be empty", i)
		case len(l.Label) > JobUIMaxLabelBytes:
			add("ui.link[%d].label is %d bytes, the limit is %d", i, len(l.Label), JobUIMaxLabelBytes)
		}

		// The length is checked before parsing so that oversized input is
		// never handed to the parser.
		switch {
		case l.URL == "":
			add("ui.link[%d].url must not be empty", i)
		case len(l.URL) > JobUIMaxURLBytes:
			add("ui.link[%d].url is %d bytes, the limit is %d", i, len(l.URL), JobUIMaxURLBytes)
		default:
			u, err := url.Parse(l.URL)
			switch {
			case err != nil:
				add("ui.link[%d].url is not a valid URL", i)
			case !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https"):
				add("ui.link[%d].url must use the http or https scheme", i)
			case u.Host == "":
				add("ui.link[%d].url must include a host", i)
			}
		}
	}

	return mErr.ErrorOrNil()
}

func joinUIErrors(errs []error) string {
	msgs := make([]string, len(errs))
	for i, err := range errs {
		msgs[i] = err.Error()
	}
	return strings.Join(msgs, "; ")
}
