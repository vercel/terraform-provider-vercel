resource "vercel_project" "example" {
  name = "example-project"
}

resource "vercel_project_static_ips" "example" {
  project_id = vercel_project.example.id
  regions    = ["iad1", "sfo1"]
}

# Share the egress IPs with the services that need to allowlist them.
output "static_ips" {
  value = vercel_project_static_ips.example.ip_addresses
}
