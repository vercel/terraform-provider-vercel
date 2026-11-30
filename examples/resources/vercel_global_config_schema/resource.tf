resource "vercel_global_config" "example" {
  name = "example"
}

resource "vercel_global_config_schema" "example" {
  id         = vercel_global_config.example.id
  definition = <<EOF
{
  "title": "Greeting",
  "type": "object",
  "properties": {
    "greeting": {
      "description": "A friendly greeting",
      "type": "string"
    }
  }
}
EOF
}
