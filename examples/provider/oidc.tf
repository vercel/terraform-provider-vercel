provider "vercel" {
  # Your CI system must keep the token in this file up to date.
  oidc_token_file_path = "/var/run/secrets/tokens/vercel"
  team                 = "your_team_slug_or_id"
}
