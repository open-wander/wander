# Client Statistics Honesty

## Context

Client detail reads the inherited `/v1/client/stats` endpoint and projects its
current CPU, memory, and disk sample. Failures are silently converted to a nil
value, while the page always renders empty charts labelled “Last 24 hours” even
though the API supplies no historical samples. That can make an unreachable
client look like a healthy zero-load client and implies data Wander does not
have.

This unit verifies the live sample projection and makes the absence of current
or historical statistics explicit. It does not introduce a metrics store or
fabricate history.

## Acceptance Criteria

- [x] Project non-zero CPU, memory, disk, and uptime values from the live host
      statistics response with deterministic core and disk ordering.
- [x] Preserve ACL token and region on the client statistics read.
- [x] Distinguish denied, unavailable, and empty current samples from genuine
      zero utilization without hiding the rest of client detail.
- [x] Remove the empty “Last 24 hours” charts and state that the inherited API
      provides only a current sample.
- [x] Cover live values, empty values, read failures, scope, and browser output.

## Technical Approach

1. Return the statistics read error separately from the projected sample.
2. Add availability/error state to client detail and render it alongside the
   current-sample section.
3. Sort CPU cores and disks before rendering, and retain zero values exactly
   when the API actually returns them.
4. Remove unused historical data structures and chart serialization from the
   client detail template.
5. Extend handler and embedded Chromium coverage, then update the parity
   records.

## Risks and Mitigations

- Host statistics are a client RPC and can fail independently of node detail.
  Keep all other detail sections usable and label the partial failure.
- An empty but successful response differs from a failed response. Render a
  dedicated no-current-samples state rather than reusing an error message.
- Historical charts require an external time-series source. Record that as a
  post-baseline enhancement instead of displaying empty chart furniture.

## Revision: 2026-12-18

The reasoning above treated history as unavailable because the API keeps
none. That does not make charts inapplicable: according to the 2026-12-18
audit, the Nomad 1.6.5 UI built client usage history in the browser by polling
`/v1/client/stats`, so charted history is baseline behaviour. A black-box
observation of that polling is not yet recorded. The allocation page now charts CPU and memory usage
over time from a capped in-memory buffer of the samples the UI agent fetches
while the page is watched (#262). The client page still shows only the
current sample; client usage history is tracked as issue #271 and is a parity
gap, not a post-baseline enhancement. The rule against fabricated or empty
history still applies.

## Revision: 2026-12-18, client usage history

The client page now charts host CPU and memory usage over time (issue #271).
The host statistics section polls `/ui/clients/{id}/stats` every three
seconds. Each poll first looks the node up with the requester's own token,
then reads `/v1/client/stats` and records the averaged CPU utilisation and the
used memory in the same capped in-memory buffer the allocation page uses: up
to one hour, at least two seconds between samples, at most 1800 samples per
client and 32 clients, keyed by region and node ID, in a buffer separate from
the allocations' one. Samples are read only after that lookup succeeds, and a
client's samples are dropped when the lookup returns 404. A sample that lacks
either CPU or memory is not recorded, so neither chart shows a false zero.

The charts are drawn from real samples only. They say that they cover only the
time since this Wander agent started watching the client, while the page was
open, for up to the last hour, and gaps mark the time nobody was viewing it.
History is lost when the UI agent restarts. The rule against fabricated or
empty history still applies, and the black-box observation of the baseline's
polling is still not recorded.
