data "vercel_marketplace_resource" "database" {
  resource_id = var.marketplace_resource_id
}

resource "vercel_marketplace_resource_connection" "portal" {
  resource_id  = data.vercel_marketplace_resource.database.id
  project_id   = vercel_project.portal.id
  environments = ["production"]
}
