resource "vercel_blob_store" "example" {
  name = "example-blob-store"
}

resource "vercel_project" "example" {
  name = "example-blob-project"
}

resource "vercel_blob_project_connection" "example" {
  blob_store_id = vercel_blob_store.example.id
  project_id    = vercel_project.example.id
  environments  = ["preview", "production"]

  # Authenticate with short-lived OIDC tokens instead of a long-lived read-write token.
  oidc_enabled             = true
  read_write_token_enabled = false
}
