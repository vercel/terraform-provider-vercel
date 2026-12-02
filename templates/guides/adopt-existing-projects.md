---
page_title: "Adopt existing Vercel projects"
description: |-
  Import an existing Vercel project or manage its protection settings separately.
---

# Adopt existing Vercel projects

Import `vercel_project` if Terraform should manage the project itself. If you only need protection settings, use the standalone resources with the existing project ID. Start with one project.

## Find the projects

Use [`vercel_projects`](../data-sources/projects) to filter by repository URL, framework, or protection settings. Set `team_id` to override the provider's default team. To look up one project by ID or name, use the [`vercel_project` data source](../data-sources/project).

Confirm the team and copy the project IDs you want into your configuration. Don't use a live protection filter as `for_each` input. If you filter on `passport_enabled = false`, enabling Passport drops the project from the results and Terraform can plan to destroy the resource that enabled it.

## Import whole projects

- **One project:** Use the [import examples](../resources/project#import) with the project ID. Specify the owning team if it isn't the provider default. Import by identity requires Terraform 1.12 or later.
- **Several projects:** With Terraform 1.14 or later, use the [list resource](../list-resources/project) and run `terraform query -generate-config-out=generated.tf` to generate resource and import blocks.

Compare the configuration with the live project before applying. The API can't return existing passwords, so supply the password if you're managing inline password protection. For an import-only apply, look for **0 to add, 0 to change, 0 to destroy** alongside the imports. Terraform can import and update a resource in the same apply.

Destroying `vercel_project` deletes the project. Use `lifecycle.prevent_destroy` to block deletion while the resource stays in configuration.

## Move protection to standalone resources

For projects already managed by `vercel_project`, transfer ownership with the flags below. Use one resource per setting, even across states.

- **[Deployment protection](../resources/project_deployment_protection#adoption-and-removal):** Set `manage_deployment_protection = false` and remove inline Vercel Authentication, password protection, and Trusted IPs. To manage only selected methods, configure those methods without importing. Import takes ownership of every enabled method; omitting one afterward disables it. Leave the write-only password arguments unset to keep the existing password.
- **[Passport](../resources/project_passport):** Set `manage_passport = false` and remove inline `passport`. Import requires Passport to be enabled. Match the existing Connect application and deployment scope.
- **[Trusted Sources](../resources/project_trusted_sources#adoption-and-removal):** Set `manage_trusted_sources = false` and remove inline `trusted_sources`. Import first, then match both lists and their rules. Apply replaces both lists, so any entry you leave out is removed. Check the same-repository Vercel CI setting too.

If you're only changing ownership, stop if the plan would change live protection. To stop managing a standalone resource without changing Vercel, use a `removed` block with `destroy = false`.

## Check visible access

Use the [inventory postcondition example](../data-sources/project_protection_inventory#optional-plan-assertions). Review the inventory and put approved `approval_key` values in configuration. If you build the list from the same live read, every new entry approves itself.

Run a normal plan with refresh enabled and project and team IDs already known. If the read waits until apply, so does the check. A pass means all reported entries were approved. The APIs don't expose every access route, so `complete` is always `false`. See `incomplete_reasons` for known gaps.
