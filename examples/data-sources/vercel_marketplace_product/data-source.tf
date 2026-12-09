data "vercel_marketplace_product" "database" {
  installation_id = data.vercel_marketplace_installation.installed.id
  product         = var.product_slug
}
