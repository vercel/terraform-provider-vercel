resource "vercel_project" "example" {
  name = "example-project"
}

resource "vercel_project_web_analytics" "example" {
  project_id = vercel_project.example.id
}
