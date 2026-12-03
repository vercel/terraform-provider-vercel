data "vercel_project_static_ips" "example" {
  project_id = "prj_xxxxxxxxxxxxxxxxxxxxxxxxxxxx"
  team_id    = "team_xxxxxxxxxxxxxxxxxxxxxxxxxxxx"
}

output "static_ips" {
  value = data.vercel_project_static_ips.example.ip_addresses
}
