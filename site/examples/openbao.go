package examples

// OpenBaoAgentConfig is loaded beside the development agent in the OpenBao
// tutorial. It sets no Vault token, so tasks log in with their workload
// identity and the token workflow stays off.
const OpenBaoAgentConfig = `vault {
  enabled = true
  address = "http://127.0.0.1:8200"

  default_identity {
    aud = ["openbao.io"]
    ttl = "1h"
  }
}`

// OpenBaoPolicy lets the tutorial job read its one secret and nothing else.
const OpenBaoPolicy = `path "secret/data/hello" {
  capabilities = ["read"]
}`

// OpenBaoRole binds the JWT auth role to the hello job in the default
// namespace. Its audience must match the agent's default_identity aud.
const OpenBaoRole = `{
  "role_type": "jwt",
  "bound_audiences": ["openbao.io"],
  "bound_claims": {
    "nomad_namespace": "default",
    "nomad_job_id": "hello"
  },
  "user_claim": "sub",
  "claim_mappings": {
    "nomad_namespace": "nomad_namespace",
    "nomad_job_id": "nomad_job_id",
    "nomad_task": "nomad_task"
  },
  "token_type": "service",
  "token_policies": ["hello-read"],
  "token_period": "30m"
}`

// OpenBaoJob reads the secret through a template. raw_exec keeps the
// tutorial free of a container runtime; the development agent enables it.
const OpenBaoJob = `job "hello" {
  group "app" {
    task "print" {
      driver = "raw_exec"

      config {
        command = "/bin/sh"
        args    = ["-c", "cat ${NOMAD_SECRETS_DIR}/greeting.txt; sleep 3600"]
      }

      vault {
        role = "hello"
      }

      template {
        data        = <<EOT
{{ with secret "secret/data/hello" }}{{ .Data.data.greeting }}{{ end }}
EOT
        destination = "secrets/greeting.txt"
      }
    }
  }
}`
