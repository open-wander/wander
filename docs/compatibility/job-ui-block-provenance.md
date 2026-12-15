# Job ui block provenance

## Evidence rules

No source, tests, patches, changelogs or documentation of Nomad releases after
1.6.5 were consulted. Public HashiCorp documentation is used for interface
names only, as the clean-room rule allows.

## Interface evidence

Recorded 2026-12-15, names only:

- https://developer.hashicorp.com/nomad/docs/job-specification/ui : HCL `ui`
  block directly under `job`, with `description` (string) and repeated `link`
  blocks that each require `label` and `url`.
- https://developer.hashicorp.com/nomad/api-docs/json-jobs : JSON keys `Ui`,
  `Description`, `Links`, `Label` and `Url`.

Neither page states any limit or any rule about the URL scheme.

## Wander requirements

Owner decisions, 2026-12-15:

- Validation refuses a link with an empty label or URL, a URL that does not
  parse, has no host or uses a scheme other than http or https, a description
  over 65536 bytes, more than 20 links, a label over 256 bytes and a URL over
  2048 bytes.
- Errors name the field path, for example `ui.link[1].url`.
- Registration refuses a ui block with 503 while any server runs a Wander
  version older than 0.2.2.

## Decisions

- Limits are measured in bytes. A URL length is checked before parsing.
- The scheme is compared case-insensitively on the parsed URL, so
  `HTTPS://Example.com` is valid and `javascript:` and `data:` are not.
- Link indexes in error paths start at zero.
- `Job.Validate` carries the check, so `job plan` reports it. `Job.Register`
  also validates the block before the admission controllers and returns 400,
  because errors from the validation hook are uncoded and map to 500. Other
  validation errors keep their mapping.
- The 503 gate exists because an older server drops the unknown `Ui` key when
  it applies a job or restores a snapshot. It fails closed when no server
  version can be read. An empty block still counts as a ui block.
- `Job.Diff` reports the block as `UI` with a `Link` object per link. Diff
  labels follow the Go field names (`URL`), not the encoded keys. An edited
  link shows as one removed and one added `Link`.
- The block is carried end to end: HCL2 job files, the `api` package (`Ui`,
  `Description`, `Links`, `Label`, `Url`), the HTTP job conversion, the state
  store and the job GET response. The legacy HCL1 parser (`jobspec/`) does not
  accept the block.

## Rendering decision

Owner decision, 2026-12-15: the job page renders the description as GitHub
Flavored Markdown with goldmark (MIT), raw HTML disabled, and sanitises the
result with bluemonday (BSD-3-Clause). Only the `http`, `https` and `mailto`
schemes are allowed, relative URLs are refused, and links carry
`rel="nofollow noopener noreferrer"`.

Links are shown as an escaped label and an escaped href with
`rel="noopener noreferrer"` and `target="_blank"`. The UI also drops any link
whose scheme is not `http` or `https`, so it does not rely on server
validation alone.

This is Wander's own design. No Nomad web UI source was consulted.
