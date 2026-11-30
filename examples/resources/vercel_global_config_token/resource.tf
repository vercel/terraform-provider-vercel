resource "vercel_global_config" "example" {
  name = "example"
}

resource "vercel_project" "example" {
  name = "edge-config-example"
}

resource "vercel_global_config_token" "example" {
  edge_config_id = vercel_global_config.example.id
  label          = "example token"
}

resource "vercel_project_environment_variable" "example" {
  project_id = vercel_project.example.id
  target     = ["production", "preview"]
  sensitive  = true
  key        = "EDGE_CONFIG"
  value      = vercel_global_config_token.example.connection_string
}
