# Connect a domain registered elsewhere. Keep DNS at the current provider.
resource "vercel_domain" "example" {
  name = "example.com"
}

# To host DNS on Vercel, enable the zone and recreate your records before
# switching nameservers at the registrar.
resource "vercel_domain" "hosted" {
  name = "example.org"
  zone = true
}

# Create a TXT record at _verification.example.org once the zone is ready.
resource "vercel_dns_record" "verification" {
  domain = vercel_domain.hosted.name
  name   = "_verification"
  type   = "TXT"
  value  = "replace-with-your-verification-token"
}

output "nameservers_for_registrar" {
  value = vercel_domain.hosted.intended_nameservers
}
