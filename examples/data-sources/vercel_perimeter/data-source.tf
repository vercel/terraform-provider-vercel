data "vercel_perimeter" "payments" {
  name = "payments-prod"
}

output "perimeter_id" {
  value = data.vercel_perimeter.payments.id
}

output "function_projects" {
  value = [
    for workload in data.vercel_perimeter.payments.authorized_workload : workload.project_id
    if contains(workload.workload_types, "function")
  ]
}
