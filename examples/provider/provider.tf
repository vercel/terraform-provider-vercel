terraform {
  required_providers {
    vercel = {
      source  = "vercel/vercel"
      version = "~> 5.32, >= 5.32.1"
    }
  }
}

provider "vercel" {
  # Set VERCEL_TERRAFORM_OIDC_TOKEN in each CI job.
  # Use the team that owns the Vercel CLI OIDC policy.
  team = "your_team_slug_or_id"
}
