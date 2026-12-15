job "ui-example" {
  datacenters = ["dc1"]

  ui {
    description = "Billing service"

    link {
      label = "Runbook"
      url   = "https://example.com/runbook"
    }

    link {
      label = "Dashboard"
      url   = "https://example.com/dash"
    }
  }

  group "g" {
    task "t" {
      driver = "docker"
    }
  }
}
