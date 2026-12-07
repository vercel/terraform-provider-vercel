resource "vercel_project" "api" {
  name = "payments-api"
}

resource "vercel_network" "iad" {
  name   = "payments-iad1"
  cidr   = "10.0.0.0/20"
  region = "iad1"
}

resource "vercel_perimeter" "payments" {
  name           = "payments-prod"
  change_message = "Allow Stripe"

  # Only allow TLS connections to these domains. All other traffic is blocked.
  policy {
    allowed_domains = ["api.stripe.com", "*.stripe.com"]
  }

  # Allow the project's functions and sandboxes to use the Perimeter.
  authorized_workload {
    project_id     = vercel_project.api.id
    workload_types = ["function", "sandbox"]
  }

  # Route allowed traffic through Secure Compute by default.
  default_route {
    type = "secure_compute"
    secure_compute_network {
      network_id = vercel_network.iad.id
      region     = vercel_network.iad.region
    }
  }

  # Send traffic for these destinations straight to the internet instead.
  route {
    domains = ["*.stripe.com"]
    type    = "direct_internet"
  }
}
