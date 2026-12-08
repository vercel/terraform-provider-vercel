data "vercel_marketplace_integration" "neon" {
  slug = "neon"
}

variable "accepted_neon_policy_urls" {
  type        = map(string)
  description = "Policy URLs you have reviewed and accepted, keyed by toc, privacy, or eula. See the Marketplace listing's policy_urls."
}

resource "vercel_marketplace_installation" "neon" {
  integration_id    = data.vercel_marketplace_integration.neon.id
  accepted_policies = var.accepted_neon_policy_urls
}

resource "vercel_integration_project_access" "portal" {
  integration_id = vercel_marketplace_installation.neon.id
  project_id     = vercel_project.portal.id
}
