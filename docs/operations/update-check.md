# Update check

A Wander agent asks `https://updates.openwander.org` about once a day whether a
newer release exists and whether a published security advisory affects the
version it runs. It logs the answer. It never downloads, installs or changes
anything.

The check is on by default since 0.4.0. An agent started with `-dev` does not
check.

## What you see

| Log line | Level | Fields |
|---|---|---|
| `a newer version is available` | info | `event=update.available`, `running`, `latest`, `release_notes_url` |
| `a security advisory affects this version` | warn | `event=update.security`, `running`, `id`, `severity`, `fixed`, `url` |

The agent logs one security line for each advisory that affects it. When the
check is on, the agent also logs at startup what it sends and how to turn it off.

A check that fails is logged at debug level. It does not affect the agent, its
jobs, leadership or the API.

## What an agent sends

Each agent sends one `POST` request with these fields and nothing else. The first
one leaves up to 30 seconds after startup.

| Field | Value |
|---|---|
| `version` | the Wander version |
| `os` | `linux`, `darwin`, `windows`, `freebsd` or `other` |
| `arch` | `amd64`, `arm64`, `arm` or `other` |
| `role` | `server` or `client`. An agent that is both sends `server`. |
| `instance_id` | 32 random hexadecimal characters |
| `cluster_id` | 32 hexadecimal characters, from the leader only |

The IDs let the project count how many agents and clusters run Wander:

- `instance_id` is created by the agent and kept in `update-check-id` in its data
  directory. It says nothing about the machine. If you delete the file, the agent
  creates a new ID at the next check.
- `cluster_id` is a SHA-256 hash derived from the random ID the cluster gave
  itself. The cluster's own ID is never sent.

The request carries no names, addresses, job data or cluster size.

The reverse proxy in front of the service keeps no access log for it. Like any
HTTPS server, it sees the connecting IP address while handling the request, but
does not record it. The [privacy notice](https://openwander.org/privacy) says what
the service keeps and for how long. The source of the service is in
[open-wander/updates](https://github.com/open-wander/updates).

## Turn it off

| Effect | Agent configuration | Environment variable |
|---|---|---|
| No check, no network request | `disable_update_check = true` | `WANDER_DISABLE_UPDATE_CHECK=1` or `CHECKPOINT_DISABLE=1` |
| Check without either ID | `disable_anonymous_signature = true` | `WANDER_DISABLE_USAGE_REPORTING=1` |

- A check without IDs is answered and not counted.
- An environment variable counts when it has any value other than an empty one, and
  it wins over the configuration file. The check is also off when `CI` is set.
- The settings are read when the agent starts. A reload does not change them.
- Set them on every agent, because each agent sends its own check.

An agent behind a proxy uses the `HTTPS_PROXY` and `NO_PROXY` variables of its
environment.
