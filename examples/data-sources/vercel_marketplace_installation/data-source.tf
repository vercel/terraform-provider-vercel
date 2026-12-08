data "vercel_marketplace_installation" "installed" {
  slug = var.integration_slug
}

# Use this for an app set up with access to selected projects.
resource "vercel_integration_project_access" "portal" {
  integration_id = data.vercel_marketplace_installation.installed.id
  project_id     = vercel_project.portal.id
}
