terraform {
  required_providers {
    vercel = {
      source  = "vercel/vercel"
      version = "~> 5.32, >= 5.32.2"
    }
  }
}

provider "vercel" {
  # Pass the job's OIDC token via VERCEL_TERRAFORM_OIDC_TOKEN.
  # Use the team that owns the Vercel CLI OIDC policy.
  team = "your_team_slug_or_id"
}
