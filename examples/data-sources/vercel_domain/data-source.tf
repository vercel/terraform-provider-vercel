# Look up a domain already on the team, for example in a separate DNS stack.
data "vercel_domain" "example" {
  name = "example.com"
}

output "current_nameservers" {
  value = data.vercel_domain.example.nameservers
}
