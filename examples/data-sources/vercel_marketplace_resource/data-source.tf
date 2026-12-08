data "vercel_marketplace_resource" "database" {
  installation_id = data.vercel_marketplace_installation.installed.id
  name            = "portal-db"
}
