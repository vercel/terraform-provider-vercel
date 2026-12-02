---
page_title: "Adopt existing Vercel projects"
description: |-
  Import a Vercel project or manage its protection settings separately.
---

# Adopt existing Vercel projects

Import `vercel_project` to manage the project itself. To manage only protection, use the standalone resources with the project ID.

## Find projects

Use [`vercel_projects`](../data-sources/projects) to list projects in a team and filter by repository, framework or protection. For one project, look it up by ID or name with [`vercel_project`](../data-sources/project).

Copy the IDs you want into your configuration. If `for_each` uses the results of `passport_enabled = false`, enabling Passport can make Terraform plan to destroy the resource that enabled it.

## Import a project

See the [import examples](../resources/project#import). You can omit the team ID if the provider already uses the owning team.

```sh
terraform import vercel_project.example team_example/prj_example
```

For bulk import, use a [list block](../list-resources/project) and `terraform query -generate-config-out=generated.tf` (Terraform 1.14+).

The API can't return existing passwords. Supply the password if you manage it inline. If you use an import block, check the plan shows the imports and **0 to add, 0 to change, 0 to destroy** before applying. Destroying a `vercel_project` resource deletes the project.

## Move protection to standalone resources

If you already manage the project with `vercel_project`, set the relevant flag to `false` and remove the matching inline settings:

- **[Deployment protection](../resources/project_deployment_protection#adoption-and-removal)** (`manage_deployment_protection`): To manage only some methods, configure them without importing. Import takes ownership of all enabled methods. After import, leaving out a method disables it. Leave the write-only password unset to keep the existing password.
- **[Passport](../resources/project_passport)** (`manage_passport`): Import while Passport is enabled. Match the Connect application and deployment scope.
- **[Trusted Sources](../resources/project_trusted_sources#adoption-and-removal)** (`manage_trusted_sources`): Import and keep both lists and their rules. Apply removes entries you leave out.

Stop if the plan changes protection you meant to keep. To drop a standalone resource from state without changing Vercel, use a `removed` block with `destroy = false`.

## Check access exceptions

Use the [inventory postcondition](../data-sources/project_protection_inventory#optional-plan-assertions) with approval keys you've reviewed and saved in configuration. Don't build the allowlist from the same read.

Plan with refresh enabled and known project and team IDs. A passing check covers only the entries the API returned. `complete` is currently always `false`.
