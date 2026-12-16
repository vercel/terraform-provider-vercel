package vercel

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/boolvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/objectvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

var (
	_ resource.Resource                     = &projectResource{}
	_ resource.ResourceWithConfigure        = &projectResource{}
	_ resource.ResourceWithImportState      = &projectResource{}
	_ resource.ResourceWithModifyPlan       = &projectResource{}
	_ resource.ResourceWithConfigValidators = &projectResource{}
)

func newProjectResource() resource.Resource {
	return &projectResource{}
}

type projectResource struct {
	client *client.Client
}

func (r *projectResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

func (r *projectResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}

	r.client = client
}

// Schema returns the schema information for a deployment resource.
func (r *projectResource) Schema(_ context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: `
Provides a Project resource.

A Project groups deployments and custom domains. To deploy on Vercel, you need to create a Project.

For more detailed information, please see the [Vercel documentation](https://vercel.com/docs/concepts/projects/overview).

To bring an existing project or its protection settings under Terraform management, see [Adopt existing Vercel projects](../guides/adopt-existing-projects).

~> The inline ` + "`environment`" + ` field is deprecated and retained for backwards compatibility. Use [vercel_project_environment_variables](project_environment_variables) to manage multiple Environment Variables or [vercel_project_environment_variable](project_environment_variable) to manage a single Environment Variable instead.
At this time you cannot use a Vercel Project resource with in-line ` + "`environment` in conjunction with any `vercel_project_environment_variables` or `vercel_project_environment_variable`" + ` resources. Doing so will cause a conflict of settings and will overwrite Environment Variables.

-> **Note:** Starting in provider version ` + "`4.8.0`" + `, environment variables require an explicit ` + "`sensitive`" + ` value. Secrets (` + "`sensitive = true`" + `) are supported in all target environments, including Development. Team environment variable policies are enforced by the Vercel API at apply time.
        `,
		Attributes: map[string]schema.Attribute{
			"team_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseNonNullStateForUnknown()},
				Description:   "The team ID to add the project to. Required when configuring a team resource if a default team has not been set in the provider.",
			},
			"name": schema.StringAttribute{
				Required: true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 52),
					stringvalidator.NoneOf("."),
					stringvalidator.RegexMatches(
						regexp.MustCompile(`^[a-z0-9.\-]+$`),
						"Project names can only contain lowercase letters, digits, dots, and hyphens",
					),
				},
				Description: "The desired name for the project.",
			},
			"build_command": schema.StringAttribute{
				Optional:    true,
				Description: "The build command for this project. If omitted, this value will be automatically detected.",
			},
			"dev_command": schema.StringAttribute{
				Optional:    true,
				Description: "The dev command for this project. If omitted, this value will be automatically detected.",
			},
			"ignore_command": schema.StringAttribute{
				Optional:    true,
				Description: "When a commit is pushed to the Git repository that is connected with your Project, its SHA will determine if a new Build has to be issued. If the SHA was deployed before, no new Build will be issued. You can customize this behavior with a command that exits with code 1 (new Build needed) or code 0.",
				Validators: []validator.String{
					stringvalidator.LengthAtMost(256),
				},
			},
			"serverless_function_region": schema.StringAttribute{
				DeprecationMessage: "This attribute is deprecated. Please use resource_config.function_default_regions instead.",
				Optional:           true,
				Computed:           true,
				Description:        "The region on Vercel's network to which your Serverless Functions are deployed. It should be close to any data source your Serverless Function might depend on. A new Deployment is required for your changes to take effect. Please see [Vercel's documentation](https://vercel.com/docs/concepts/edge-network/regions) for a full list of regions.",
				Validators: []validator.String{
					validateServerlessFunctionRegion(),
					stringvalidator.ConflictsWith(
						path.MatchRoot("serverless_function_region"),
						path.MatchRoot("resource_config").AtName("function_default_regions"),
					),
				},
			},
			"node_version": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
				Validators: []validator.String{
					stringvalidator.OneOf(
						"18.x",
						"20.x",
						"22.x",
						"24.x",
						"26.x",
					),
				},
				Description: "The version of Node.js that is used in the Build Step and for Serverless Functions. A new Deployment is required for your changes to take effect.",
			},
			"environment": schema.SetNestedAttribute{
				Description:        "A set of Environment Variables that should be configured for the project. Deprecated: use `vercel_project_environment_variables` or `vercel_project_environment_variable` instead. Retained for backwards compatibility.",
				DeprecationMessage: "The inline environment field is deprecated and retained for backwards compatibility. Use vercel_project_environment_variables or vercel_project_environment_variable instead. Do not manage the same project with both inline environment and separate environment variable resources.",
				Optional:           true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"target": schema.SetAttribute{
							Description: "The environments that the Environment Variable should be present on. Valid targets are either `production`, `preview`, or `development`. At least one of `target` or `custom_environment_ids` must be set.",
							ElementType: types.StringType,
							Validators: []validator.Set{
								setvalidator.ValueStringsAre(stringvalidator.OneOf("production", "preview", "development")),
								setvalidator.SizeAtLeast(1),
								setvalidator.AtLeastOneOf(
									path.MatchRelative().AtParent().AtName("target"),
									path.MatchRelative().AtParent().AtName("custom_environment_ids"),
								),
							},
							Optional: true,
							Computed: true,
							PlanModifiers: []planmodifier.Set{
								setplanmodifier.UseNonNullStateForUnknown(),
							},
						},
						"custom_environment_ids": schema.SetAttribute{
							Description: "The IDs of Custom Environments that the Environment Variable should be present on. At least one of `target` or `custom_environment_ids` must be set.",
							ElementType: types.StringType,
							Validators: []validator.Set{
								setvalidator.SizeAtLeast(1),
								setvalidator.AtLeastOneOf(
									path.MatchRelative().AtParent().AtName("target"),
									path.MatchRelative().AtParent().AtName("custom_environment_ids"),
								),
							},
							Optional: true,
							Computed: true,
							PlanModifiers: []planmodifier.Set{
								setplanmodifier.UseNonNullStateForUnknown(),
							},
						},
						"git_branch": schema.StringAttribute{
							Description: "The git branch of the Environment Variable.",
							Optional:    true,
						},
						"key": schema.StringAttribute{
							Description: "The name of the Environment Variable.",
							Required:    true,
						},
						"value": schema.StringAttribute{
							Description: "The value of the Environment Variable.",
							Required:    true,
							Sensitive:   true,
						},
						"id": schema.StringAttribute{
							Description: "The ID of the Environment Variable.",
							Computed:    true,
						},
						"sensitive": schema.BoolAttribute{
							Description: "Whether the Environment Variable is sensitive (meaning it cannot be read via the API or Vercel Dashboard once set). This must be explicitly set. Secrets are supported in all target environments, including Development.",
							Required:    true,
						},
						"visibility": environmentVariableVisibilitySchemaAttribute(),
						"comment": schema.StringAttribute{
							Description: "A comment explaining what the environment variable is for.",
							Optional:    true,
							Computed:    true,
							Validators: []validator.String{
								stringvalidator.LengthBetween(0, 1000),
							},
						},
					},
				},
			},
			"framework": schema.StringAttribute{
				Optional:    true,
				Description: "The framework that is being used for this project. If omitted, no framework is selected.",
				Validators: []validator.String{
					validateFramework(),
				},
			},
			"git_repository": schema.SingleNestedAttribute{
				Validators:    []validator.Object{cursorOriginRepositoryValidator{}},
				Description:   "The Git repository connected to the project. Pushes trigger deployments automatically. Install the corresponding [GitHub](https://vercel.com/docs/concepts/git/vercel-for-github), [GitLab](https://vercel.com/docs/concepts/git/vercel-for-gitlab), or [Bitbucket](https://vercel.com/docs/concepts/git/vercel-for-bitbucket) integration first. For [Cursor Origin](https://vercel.com/changelog/deploy-cursor-origin-repositories-with-vercel-in-public-beta-1IMeRfumXNxrZcHnz7aRRX), connect the Origin workspace to the Vercel team first and use a Vercel token with permission to link repositories as a user. Existing Origin links stay connected when this attribute was previously absent from state and is still omitted. To manage an existing link, declare it here or import the project with a matching block.",
				Optional:      true,
				PlanModifiers: []planmodifier.Object{objectplanmodifier.UseNonNullStateForUnknown()},
				Attributes: map[string]schema.Attribute{
					"type": schema.StringAttribute{
						Description: "The Git provider of the repository. One of `github`, `gitlab`, `bitbucket`, or `cursor-origin`.",
						Required:    true,
						Validators: []validator.String{
							stringvalidator.OneOf("github", "gitlab", "bitbucket", client.GitProviderCursorOrigin),
						},
					},
					"repo": schema.StringAttribute{
						Description: "The name of the Git repository, for example `vercel/next.js`. For Cursor Origin, use `workspace/repository`.",
						Required:    true,
					},
					"production_branch": schema.StringAttribute{
						Description:   "By default, every commit pushed to the main branch will trigger a Production Deployment instead of the usual Preview Deployment. You can switch to a different branch here.",
						Optional:      true,
						Computed:      true,
						PlanModifiers: []planmodifier.String{projectProductionBranchPlanModifier{}},
					},
					"deploy_hooks": schema.SetNestedAttribute{
						Description: "Deploy hooks are unique URLs that allow you to trigger a deployment of a given branch. See https://vercel.com/docs/deployments/deploy-hooks for full information.",
						Optional:    true,
						NestedObject: schema.NestedAttributeObject{
							Attributes: map[string]schema.Attribute{
								"id": schema.StringAttribute{
									Description: "The ID of the deploy hook.",
									Computed:    true,
								},
								"name": schema.StringAttribute{
									Description: "The name of the deploy hook.",
									Required:    true,
								},
								"ref": schema.StringAttribute{
									Description: "The branch or commit hash that should be deployed.",
									Required:    true,
								},
								"url": schema.StringAttribute{
									Description: "A URL that, when a POST request is made to, will trigger a new deployment.",
									Computed:    true,
									Sensitive:   true,
								},
							},
						},
					},
				},
			},
			"vercel_authentication": schema.SingleNestedAttribute{
				Description:   "Ensures visitors to your Preview Deployments are logged into Vercel and have a minimum of Viewer access on your team.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Object{projectAuthenticationPlanModifier{}},
				Attributes: map[string]schema.Attribute{
					"deployment_type": schema.StringAttribute{
						Description:   "The deployment environment to protect. When omitted on creation, inherits the team default (Standard Protection when the team has no default). Must be one of `standard_protection_new` (Standard Protection), `standard_protection` (Legacy Standard Protection), `all_deployments`, `only_preview_deployments`, or `none`.",
						Optional:      true,
						Computed:      true,
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
						Validators: []validator.String{
							stringvalidator.OneOf("standard_protection_new", "standard_protection", "all_deployments", "only_preview_deployments", "none"),
						},
					},
				},
			},
			"manage_deployment_protection": schema.BoolAttribute{
				Description: "Whether this resource manages Vercel Authentication, password protection, and Trusted IPs. Defaults to true. Set false and omit those inline attributes when using the standalone vercel_project_deployment_protection resource. All three fields are then omitted from project requests. Passport, bypasses, and the project lifecycle are unaffected.",
				Optional:    true, Computed: true, Default: booldefault.StaticBool(true),
			},
			"manage_trusted_sources": schema.BoolAttribute{
				Description: "Whether this resource manages Trusted Sources. Defaults to true. Set false and omit trusted_sources when using the standalone vercel_project_trusted_sources resource; project requests then never write Trusted Sources. This does not clear existing Trusted Sources. vercel_project still owns the project lifecycle.",
				Optional:    true, Computed: true, Default: booldefault.StaticBool(true),
			},
			"manage_passport": schema.BoolAttribute{
				Description: "Whether this resource manages Passport. Defaults to true. Set false and omit passport when using the standalone vercel_project_passport resource; project updates then never write Passport. This does not disable Passport. vercel_project still owns the project lifecycle.",
				Optional:    true, Computed: true, Default: booldefault.StaticBool(true),
			},
			"passport": passportResourceSchema("Protect deployments with your own identity provider using an existing Vercel Connect OAuth application.", "manage_passport"),
			"password_protection": schema.SingleNestedAttribute{
				Description: "Ensures visitors of your Preview Deployments must enter a password in order to gain access.",
				Optional:    true,
				Attributes: map[string]schema.Attribute{
					"password": schema.StringAttribute{
						Description: "The password that visitors must enter to gain access to your Preview Deployments. Drift detection is not possible for this field.",
						Required:    true,
						Sensitive:   true,
						Validators: []validator.String{
							stringvalidator.LengthBetween(1, 72),
						},
					},
					"deployment_type": schema.StringAttribute{
						Required:      true,
						Description:   "The deployment environment to protect. Must be one of `standard_protection_new` (Standard Protection), `standard_protection` (Legacy Standard Protection), `all_deployments`, or `only_preview_deployments`.",
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
						Validators: []validator.String{
							stringvalidator.OneOf("standard_protection_new", "standard_protection", "all_deployments", "only_preview_deployments"),
						},
					},
				},
			},
			"trusted_ips": schema.SingleNestedAttribute{
				Description: "Ensures only visitors from an allowed IP address can access your deployment.",
				Optional:    true,
				Attributes: map[string]schema.Attribute{
					"addresses": schema.SetNestedAttribute{
						Description:   "The allowed IP addressses and CIDR ranges with optional descriptions.",
						Required:      true,
						PlanModifiers: []planmodifier.Set{setplanmodifier.UseNonNullStateForUnknown()},
						NestedObject: schema.NestedAttributeObject{
							Attributes: map[string]schema.Attribute{
								"value": schema.StringAttribute{
									Description: "The address or CIDR range that can access deployments.",
									Required:    true,
									Sensitive:   true,
								},
								"note": schema.StringAttribute{
									Description: "A description for the value",
									Optional:    true,
								},
							},
						},
						Validators: []validator.Set{
							setvalidator.SizeAtLeast(1),
						},
					},
					"deployment_type": schema.StringAttribute{
						Required:      true,
						Description:   "The deployment environment to protect. Must be one of `standard_protection_new` (Standard Protection), `standard_protection` (Legacy Standard Protection), `all_deployments`, `only_production_deployments`, or `only_preview_deployments`.",
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
						Validators: []validator.String{
							stringvalidator.OneOf("standard_protection_new", "standard_protection", "all_deployments", "only_production_deployments", "only_preview_deployments"),
						},
					},
					"protection_mode": schema.StringAttribute{
						Optional:      true,
						Computed:      true,
						Default:       stringdefault.StaticString("trusted_ip_required"),
						Description:   "Whether or not Trusted IPs is optional to access a deployment. Must be either `trusted_ip_required` or `trusted_ip_optional`. `trusted_ip_optional` is only available with Standalone Trusted IPs.",
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
						Validators: []validator.String{
							stringvalidator.OneOf("trusted_ip_required", "trusted_ip_optional"),
						},
					},
				},
			},
			"trusted_sources": schema.SingleNestedAttribute{
				Description: "Allows configured Vercel projects and external sources to reach this project's protected deployments using short-lived OIDC tokens.",
				Optional:    true,
				Attributes: map[string]schema.Attribute{
					"projects":         trustedSourcesProjectsResourceSchema(),
					"external_sources": trustedSourcesExternalSourcesResourceSchema(),
				},
			},
			"oidc_token_config": schema.SingleNestedAttribute{
				Description: "Configuration for OpenID Connect (OIDC) tokens.",
				Optional:    true,
				Computed:    true,
				Attributes: map[string]schema.Attribute{
					"issuer_mode": schema.StringAttribute{
						Optional:      true,
						Computed:      true,
						Default:       stringdefault.StaticString("team"),
						Description:   "Configures the URL of the `iss` claim. `team` = `https://oidc.vercel.com/[team_slug]` `global` = `https://oidc.vercel.com`",
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
						Validators: []validator.String{
							stringvalidator.OneOf("team", "global"),
						},
					},
				},
				Default: objectdefault.StaticValue(types.ObjectValueMust(
					map[string]attr.Type{
						"issuer_mode": types.StringType,
					},
					map[string]attr.Value{
						"issuer_mode": types.StringValue("team"),
					},
				)),
			},
			"options_allowlist": schema.SingleNestedAttribute{
				Description: "Disable Deployment Protection for CORS preflight `OPTIONS` requests for a list of paths.",
				Optional:    true,
				Attributes: map[string]schema.Attribute{
					"paths": schema.SetNestedAttribute{
						Description:   "The allowed paths for the OPTIONS Allowlist. Incoming requests will bypass Deployment Protection if they have the method `OPTIONS` and **start with** one of the path values.",
						Required:      true,
						PlanModifiers: []planmodifier.Set{setplanmodifier.UseNonNullStateForUnknown()},
						NestedObject: schema.NestedAttributeObject{
							Attributes: map[string]schema.Attribute{
								"value": schema.StringAttribute{
									Description: "The path prefix to compare with the incoming request path.",
									Required:    true,
								},
							},
						},
						Validators: []validator.Set{
							setvalidator.SizeAtLeast(1),
						},
					},
				},
			},
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
			},
			"install_command": schema.StringAttribute{
				Optional:    true,
				Description: "The install command for this project. If omitted, this value will be automatically detected.",
			},
			"output_directory": schema.StringAttribute{
				Optional:    true,
				Description: "The output directory of the project. If omitted, this value will be automatically detected.",
			},
			"preview_deployment_suffix": schema.StringAttribute{
				Optional:    true,
				Description: "The preview deployment suffix to apply to preview deployment URLs for this project. If not set, Vercel's default suffix will be used.",
			},
			"public_source": schema.BoolAttribute{
				Optional:           true,
				DeprecationMessage: "This attribute is deprecated and no longer has any effect. The public source feature has been removed from Vercel, so this value is ignored and no longer sent to the API. It will be removed in a future major version of this provider.",
				Description:        "Deprecated. The public source feature has been removed from Vercel; this attribute no longer has any effect.",
			},
			"root_directory": schema.StringAttribute{
				Optional:    true,
				Description: "The name of a directory or relative path to the source code of your project. If omitted, it will default to the project root.",
			},
			"automatically_expose_system_environment_variables": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
				Description:   "Vercel provides a set of Environment Variables that are automatically populated by the System, such as the URL of the Deployment or the name of the Git branch deployed. To expose them to your Deployments, enable this field",
			},
			"enable_affected_projects_deployments": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
				Description:   "When enabled, Vercel will automatically deploy all projects that are affected by a change to this project.",
			},
			"git_comments": schema.SingleNestedAttribute{
				MarkdownDescription: "Configuration for Git comments. Omitting this attribute or setting it to `null` leaves existing settings unchanged. A `null` value read from Vercel means no explicit override: by default, pull request comments are enabled and commit comments are disabled. To manage these settings explicitly, set both `on_pull_request` and `on_commit`.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				Validators:          []validator.Object{objectvalidator.AlsoRequires(path.MatchRelative().AtName("on_pull_request"), path.MatchRelative().AtName("on_commit"))},
				Attributes: map[string]schema.Attribute{
					"on_pull_request": schema.BoolAttribute{
						Description: "Whether Pull Request comments are enabled. Required when git_comments is configured.",
						Optional:    true,
						Computed:    true,
					},
					"on_commit": schema.BoolAttribute{
						Description: "Whether Commit comments are enabled. Required when git_comments is configured.",
						Optional:    true,
						Computed:    true,
					},
				},
			},
			"git_provider_options": schema.SingleNestedAttribute{
				MarkdownDescription: "Git provider options",
				Optional:            true,
				Computed:            true,
				Attributes: map[string]schema.Attribute{
					"require_verified_commits": schema.BoolAttribute{
						MarkdownDescription: "Whether to require verified commits",
						Optional:            true,
						Computed:            true,
					},
					"create_deployments": schema.BoolAttribute{
						MarkdownDescription: "Whether Vercel creates GitHub Deployments for this project, which send `deployment_status` events to GitHub. This matches the `deployment_status` Events toggle in the project's Git settings. Setting this to `false` does not stop Git pushes from triggering Vercel deployments.",
						Optional:            true,
						Computed:            true,
					},
					"repository_dispatch_events": schema.BoolAttribute{
						MarkdownDescription: "Whether to enable repository dispatch events",
						Optional:            true,
						Computed:            true,
					},
					"git_commit_status": schema.BoolAttribute{
						MarkdownDescription: "Whether Vercel should post git commit statuses for this project. Defaults to `true` when unset.",
						Optional:            true,
						Computed:            true,
					},
					"consolidated_git_commit_status": schema.SingleNestedAttribute{
						MarkdownDescription: "**Beta:** Configuration for consolidated git commit status reporting. When enabled, Vercel posts a single consolidated commit status instead of one per deployment. This feature is in beta and may change in backwards-incompatible ways.",
						Optional:            true,
						Computed:            true,
						Attributes: map[string]schema.Attribute{
							"enabled": schema.BoolAttribute{
								MarkdownDescription: "**Beta:** Whether consolidated commit status is enabled.",
								Required:            true,
							},
							"propagate_failures": schema.BoolAttribute{
								MarkdownDescription: "**Beta:** Whether to propagate individual deployment failures to the consolidated status.",
								Required:            true,
							},
						},
					},
				},
			},
			"preview_comments": schema.BoolAttribute{
				Description:        "Enables the Vercel Toolbar on your preview deployments.",
				DeprecationMessage: "Use `enable_preview_feedback` instead. This attribute will be removed in a future version.",
				Optional:           true,
				Computed:           true,
				PlanModifiers:      []planmodifier.Bool{projectPreviewFeedbackPlanModifier{otherAttribute: "enable_preview_feedback"}},
				Validators: []validator.Bool{boolvalidator.ConflictsWith(
					path.MatchRoot("preview_comments"),
					path.MatchRoot("enable_preview_feedback"),
				)},
			},
			"enable_preview_feedback": schema.BoolAttribute{
				Description:   "Enables the Vercel Toolbar on your preview deployments.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{projectPreviewFeedbackPlanModifier{otherAttribute: "preview_comments"}},
				Validators: []validator.Bool{boolvalidator.ConflictsWith(
					path.MatchRoot("preview_comments"),
					path.MatchRoot("enable_preview_feedback"),
				)},
			},
			"enable_production_feedback": schema.BoolAttribute{
				Description:   "Enables the Vercel Toolbar on your production deployments: one of on, off or default.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"preview_deployments_disabled": schema.BoolAttribute{
				Description:   "Disable creation of Preview Deployments for this project.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
			},
			"auto_assign_custom_domains": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Automatically assign custom production domains after each Production deployment via merge to the production branch or Vercel CLI deploy with --prod. Defaults to `true`",
				Default:     booldefault.StaticBool(true),
			},
			"git_lfs": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
				Description:   "Enables Git LFS support. Git LFS replaces large files such as audio samples, videos, datasets, and graphics with text pointers inside Git, while storing the file contents on a remote server like GitHub.com or GitHub Enterprise.",
			},
			"function_failover": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
				Description:   "Automatically failover Serverless Functions to the nearest region. You can customize regions through vercel.json. A new Deployment is required for your changes to take effect.",
			},
			"customer_success_code_visibility": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
				Description:   "Allows Vercel Customer Support to inspect all Deployments' source code in this project to assist with debugging.",
			},
			"protected_sourcemaps": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
				Description:   "Specifies whether sourcemaps are protected and require authentication to access.",
			},
			"git_fork_protection": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "Ensures that pull requests targeting your Git repository must be authorized by a member of your Team before deploying if your Project has Environment Variables or if the pull request includes a change to vercel.json. Defaults to `true`.",
			},
			"prioritise_production_builds": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
				Description:   "If enabled, builds for the Production environment will be prioritized over Preview environments.",
			},
			"directory_listing": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
				Description:   "If no index file is present within a directory, the directory contents will be displayed.",
			},
			"skew_protection": schema.StringAttribute{
				Optional:    true,
				Description: "Ensures that outdated clients always fetch the correct version for a given deployment. This value defines how long Vercel keeps Skew Protection active.",
				Validators: []validator.String{
					stringvalidator.OneOf("30 minutes", "4 hours", "12 hours", "1 day", "2 days", "7 days"),
				},
			},
			"resource_config": schema.SingleNestedAttribute{
				Description: "Resource Configuration for the project.",
				Optional:    true,
				Computed:    true,
				Attributes: map[string]schema.Attribute{
					// This is actually "function_default_memory_type" in the API schema, but for better convention, we use "cpu" and do translation in the provider.
					"function_default_cpu_type": schema.StringAttribute{
						Description: "The amount of CPU available to your Serverless Functions. Should be one of 'standard_legacy' (0.6vCPU), 'standard' (1vCPU) or 'performance' (1.7vCPUs).",
						Optional:    true,
						Computed:    true,
						Validators: []validator.String{
							stringvalidator.OneOf("standard_legacy", "standard", "performance"),
						},
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
					},
					"function_default_timeout": schema.Int64Attribute{
						Description: "The default timeout for Serverless Functions.",
						Optional:    true,
						Computed:    true,
						Validators: []validator.Int64{
							int64validator.AtLeast(1),
							int64validator.AtMost(900),
						},
						PlanModifiers: []planmodifier.Int64{int64planmodifier.UseNonNullStateForUnknown()},
					},
					"function_default_regions": schema.SetAttribute{
						Description: "The default regions for Serverless Functions. Must be an array of valid region identifiers.",
						ElementType: types.StringType,
						Optional:    true,
						Computed:    true,
						Validators: []validator.Set{
							setvalidator.ValueStringsAre(
								validateServerlessFunctionRegion(),
							),
							setvalidator.ConflictsWith(
								path.MatchRoot("serverless_function_region"),
								path.MatchRoot("resource_config").AtName("function_default_regions"),
							),
						},
					},
					"fluid": schema.BoolAttribute{
						Description:   "Enable fluid compute for your Vercel Functions to automatically manage concurrency and optimize performance. Vercel will handle the defaults to ensure the best experience for your workload.",
						Optional:      true,
						Computed:      true,
						PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
					},
				},
			},
			"on_demand_concurrent_builds": schema.BoolAttribute{
				Description:   "Instantly scale build capacity to skip the queue, even if all build slots are in use. You can also choose a larger build machine; charges apply per minute if it exceeds your team's default.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
			},
			"build_machine_type": schema.StringAttribute{
				Description: "The build machine type to use for this project. Must be one of \"basic\", \"standard\", \"enhanced\", \"turbo\", or \"elastic\". When set to \"elastic\", Vercel automatically adjusts the underlying machine type based on build duration.",
				Optional:    true,
				Computed:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("basic", "standard", "enhanced", "turbo", "elastic"),
				},
			},
		},
	}
}

func trustedSourcesProjectsResourceSchema() schema.SetNestedAttribute {
	return schema.SetNestedAttribute{
		Description: "Vercel projects in the same team that can reach this project's protected deployments.",
		Optional:    true,
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"project_id": schema.StringAttribute{
					Description: "The trusted Vercel project ID.",
					Required:    true,
					Validators: []validator.String{
						stringvalidator.LengthBetween(1, 64),
					},
				},
				"label": schema.StringAttribute{
					Description: "A label or description for the trusted project.",
					Optional:    true,
					Validators: []validator.String{
						stringvalidator.LengthBetween(1, 100),
					},
				},
				"custom_allow": schema.SetNestedAttribute{
					Description: "Optional overrides for default same-environment matching. Omit to use the API defaults. An empty set denies access and is only allowed for the current project.",
					Optional:    true,
					NestedObject: schema.NestedAttributeObject{
						Attributes: trustedSourcesAccessRuleResourceSchema(),
					},
					Validators: []validator.Set{
						setvalidator.SizeAtMost(20),
					},
				},
			},
		},
		Validators: []validator.Set{
			setvalidator.SizeAtMost(100),
		},
	}
}

func trustedSourcesExternalSourcesResourceSchema() schema.SetNestedAttribute {
	return schema.SetNestedAttribute{
		Description: "External sources that can reach this project's protected deployments using short-lived OIDC tokens.",
		Optional:    true,
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"issuer": schema.StringAttribute{
					Description: "The OIDC issuer URL.",
					Required:    true,
					Validators: []validator.String{
						stringvalidator.LengthBetween(1, 512),
					},
				},
				"label": schema.StringAttribute{
					Description: "A label or description for the trusted external source entry.",
					Optional:    true,
					Validators: []validator.String{
						stringvalidator.LengthBetween(1, 100),
					},
				},
				"to": schema.SingleNestedAttribute{
					Description: "The target environments on this project that may be accessed.",
					Required:    true,
					Attributes:  trustedSourcesEnvMatcherResourceSchema(),
				},
				"claims": schema.MapAttribute{
					Description: "Claims that must match on the OIDC token. Each key is a claim name, and each value is a set of accepted values. The API requires `aud` and issuer-specific identity claims.",
					Required:    true,
					ElementType: trustedSourcesClaimValuesType,
				},
			},
		},
	}
}

func trustedSourcesAccessRuleResourceSchema() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"from": schema.SingleNestedAttribute{
			Description: "The source environments on the trusted project that are allowed to access the target environments.",
			Required:    true,
			Attributes:  trustedSourcesEnvMatcherResourceSchema(),
		},
		"to": schema.SingleNestedAttribute{
			Description: "The target environments on this project that may be accessed.",
			Required:    true,
			Attributes:  trustedSourcesEnvMatcherResourceSchema(),
		},
	}
}

func trustedSourcesEnvMatcherResourceSchema() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"slugs": schema.SetAttribute{
			Description: "System environment slugs (`production`, `preview`, `development`) or custom environment slugs.",
			ElementType: types.StringType,
			Optional:    true,
			Validators: []validator.Set{
				setvalidator.SizeAtLeast(1),
				setvalidator.SizeAtMost(10),
				setvalidator.AtLeastOneOf(
					path.MatchRelative().AtParent().AtName("slugs"),
					path.MatchRelative().AtParent().AtName("preset"),
				),
			},
		},
		"preset": schema.StringAttribute{
			Description: "Named environment preset. Currently only `all-custom` is supported.",
			Optional:    true,
			Validators: []validator.String{
				stringvalidator.OneOf("all-custom"),
				stringvalidator.AtLeastOneOf(
					path.MatchRelative().AtParent().AtName("slugs"),
					path.MatchRelative().AtParent().AtName("preset"),
				),
			},
		},
	}
}

func (r *projectResource) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		&fluidComputeBasicCPUValidator{},
		&projectPassportOwnershipValidator{},
		&projectProtectionOwnershipValidator{},
		&projectTrustedSourcesOwnershipValidator{},
	}
}

// Project reflects the state terraform stores internally for a project.
type Project struct {
	ManageDeploymentProtection        types.Bool   `tfsdk:"manage_deployment_protection"`
	ManagePassport                    types.Bool   `tfsdk:"manage_passport"`
	ManageTrustedSources              types.Bool   `tfsdk:"manage_trusted_sources"`
	Passport                          types.Object `tfsdk:"passport"`
	BuildCommand                      types.String `tfsdk:"build_command"`
	DevCommand                        types.String `tfsdk:"dev_command"`
	Environment                       types.Set    `tfsdk:"environment"`
	Framework                         types.String `tfsdk:"framework"`
	GitRepository                     types.Object `tfsdk:"git_repository"`
	ID                                types.String `tfsdk:"id"`
	IgnoreCommand                     types.String `tfsdk:"ignore_command"`
	InstallCommand                    types.String `tfsdk:"install_command"`
	Name                              types.String `tfsdk:"name"`
	NodeVersion                       types.String `tfsdk:"node_version"`
	OutputDirectory                   types.String `tfsdk:"output_directory"`
	PreviewDeploymentSuffix           types.String `tfsdk:"preview_deployment_suffix"`
	PublicSource                      types.Bool   `tfsdk:"public_source"`
	RootDirectory                     types.String `tfsdk:"root_directory"`
	ServerlessFunctionRegion          types.String `tfsdk:"serverless_function_region"`
	TeamID                            types.String `tfsdk:"team_id"`
	VercelAuthentication              types.Object `tfsdk:"vercel_authentication"`
	PasswordProtection                types.Object `tfsdk:"password_protection"`
	TrustedIps                        types.Object `tfsdk:"trusted_ips"`
	TrustedSources                    types.Object `tfsdk:"trusted_sources"`
	OIDCTokenConfig                   types.Object `tfsdk:"oidc_token_config"`
	OptionsAllowlist                  types.Object `tfsdk:"options_allowlist"`
	AutoExposeSystemEnvVars           types.Bool   `tfsdk:"automatically_expose_system_environment_variables"`
	GitComments                       types.Object `tfsdk:"git_comments"`
	GitProviderOptions                types.Object `tfsdk:"git_provider_options"`
	PreviewComments                   types.Bool   `tfsdk:"preview_comments"`
	EnablePreviewFeedback             types.Bool   `tfsdk:"enable_preview_feedback"`
	EnableProductionFeedback          types.Bool   `tfsdk:"enable_production_feedback"`
	PreviewDeploymentsDisabled        types.Bool   `tfsdk:"preview_deployments_disabled"`
	AutoAssignCustomDomains           types.Bool   `tfsdk:"auto_assign_custom_domains"`
	GitLFS                            types.Bool   `tfsdk:"git_lfs"`
	FunctionFailover                  types.Bool   `tfsdk:"function_failover"`
	CustomerSuccessCodeVisibility     types.Bool   `tfsdk:"customer_success_code_visibility"`
	ProtectedSourcemaps               types.Bool   `tfsdk:"protected_sourcemaps"`
	GitForkProtection                 types.Bool   `tfsdk:"git_fork_protection"`
	PrioritiseProductionBuilds        types.Bool   `tfsdk:"prioritise_production_builds"`
	DirectoryListing                  types.Bool   `tfsdk:"directory_listing"`
	EnableAffectedProjectsDeployments types.Bool   `tfsdk:"enable_affected_projects_deployments"`
	SkewProtection                    types.String `tfsdk:"skew_protection"`
	ResourceConfig                    types.Object `tfsdk:"resource_config"`
	OnDemandConcurrentBuilds          types.Bool   `tfsdk:"on_demand_concurrent_builds"`
	BuildMachineType                  types.String `tfsdk:"build_machine_type"`
}

type GitComments struct {
	OnPullRequest types.Bool `tfsdk:"on_pull_request"`
	OnCommit      types.Bool `tfsdk:"on_commit"`
}

func (g *GitComments) toUpdateProjectRequest() *client.GitComments {
	if g == nil {
		return nil
	}
	return &client.GitComments{
		OnPullRequest: g.OnPullRequest.ValueBool(),
		OnCommit:      g.OnCommit.ValueBool(),
	}
}

func (p Project) RequiresUpdateAfterCreation() bool {
	return (!p.Passport.IsNull() && !p.Passport.IsUnknown()) ||
		(!p.PasswordProtection.IsNull() && !p.PasswordProtection.IsUnknown()) ||
		(!p.TrustedIps.IsNull() && !p.TrustedIps.IsUnknown()) ||
		(!p.TrustedSources.IsNull() && !p.TrustedSources.IsUnknown()) ||
		(!p.OIDCTokenConfig.IsNull() && !p.OIDCTokenConfig.IsUnknown()) ||
		(!p.OptionsAllowlist.IsNull() && !p.OptionsAllowlist.IsUnknown()) ||
		(!p.GitProviderOptions.IsNull() && !p.GitProviderOptions.IsUnknown()) ||
		knownBool(p.AutoExposeSystemEnvVars) ||
		(!p.GitComments.IsNull() && !p.GitComments.IsUnknown()) ||
		(knownBool(p.AutoAssignCustomDomains) && !p.AutoAssignCustomDomains.ValueBool()) ||
		knownBool(p.GitLFS) ||
		knownBool(p.FunctionFailover) ||
		knownBool(p.CustomerSuccessCodeVisibility) ||
		knownBool(p.ProtectedSourcemaps) ||
		(knownBool(p.GitForkProtection) && !p.GitForkProtection.ValueBool()) ||
		knownBool(p.PrioritiseProductionBuilds) ||
		knownBool(p.DirectoryListing) ||
		knownString(p.SkewProtection) ||
		knownString(p.NodeVersion)
}

var nullProject = Project{
	/* As this is read only, none of these fields are specified - so treat them all as Null */
	BuildCommand:    types.StringNull(),
	DevCommand:      types.StringNull(),
	InstallCommand:  types.StringNull(),
	OutputDirectory: types.StringNull(),
	PublicSource:    types.BoolNull(),
	Environment:     types.SetNull(envVariableElemType),
}

func (p *Project) environment(ctx context.Context) ([]EnvironmentItem, error) {
	if p.Environment.IsNull() || p.Environment.IsUnknown() {
		return nil, nil
	}

	var vars []EnvironmentItem
	err := p.Environment.ElementsAs(ctx, &vars, true)
	if err != nil {
		return nil, fmt.Errorf("error reading project environment variables: %s", err)
	}
	return vars, nil
}

func parseEnvironment(ctx context.Context, vars []EnvironmentItem) (out []client.EnvironmentVariable, diags diag.Diagnostics) {
	for _, e := range vars {
		var target []string
		diags = e.Target.ElementsAs(ctx, &target, true)
		if diags.HasError() {
			return out, diags
		}
		var customEnvironmentIDs []string
		diags = e.CustomEnvironmentIDs.ElementsAs(ctx, &customEnvironmentIDs, true)
		if diags.HasError() {
			return out, diags
		}

		envVariableType, visibility, diags := resolveEnvVarTypeAndVisibility(e.Sensitive, e.Visibility)
		if diags.HasError() {
			return out, diags
		}

		out = append(out, client.EnvironmentVariable{
			Key:                  e.Key.ValueString(),
			Value:                e.Value.ValueString(),
			Target:               target,
			CustomEnvironmentIDs: customEnvironmentIDs,
			GitBranch:            e.GitBranch.ValueStringPointer(),
			Type:                 envVariableType,
			Visibility:           visibility,
			ID:                   e.ID.ValueString(),
			Comment:              e.Comment.ValueString(),
		})
	}
	return out, nil
}

func (p *Project) gitRepository(ctx context.Context) (*GitRepository, diag.Diagnostics) {
	if p.GitRepository.IsNull() || p.GitRepository.IsUnknown() {
		return nil, nil
	}
	var gr GitRepository
	diags := p.GitRepository.As(ctx, &gr, basetypes.ObjectAsOptions{
		UnhandledNullAsEmpty:    true,
		UnhandledUnknownAsEmpty: true,
	})
	if diags.HasError() {
		return nil, diags
	}
	return &gr, nil
}

func (p *Project) passwordProtection(ctx context.Context) (*PasswordProtectionWithPassword, diag.Diagnostics) {
	if p.PasswordProtection.IsNull() || p.PasswordProtection.IsUnknown() {
		return nil, nil
	}
	var pp PasswordProtectionWithPassword
	diags := p.PasswordProtection.As(ctx, &pp, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})
	if diags.HasError() {
		return nil, diags
	}
	return &pp, nil
}

func (p *Project) trustedIps(ctx context.Context) (*TrustedIps, diag.Diagnostics) {
	if p.TrustedIps.IsNull() || p.TrustedIps.IsUnknown() {
		return nil, nil
	}
	var ti TrustedIps
	diags := p.TrustedIps.As(ctx, &ti, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})
	if diags.HasError() {
		return nil, diags
	}
	return &ti, nil
}

func (p *Project) trustedSources(ctx context.Context) (*TrustedSources, diag.Diagnostics) {
	if p.TrustedSources.IsNull() || p.TrustedSources.IsUnknown() {
		return nil, nil
	}
	var ts TrustedSources
	diags := p.TrustedSources.As(ctx, &ts, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})
	if diags.HasError() {
		return nil, diags
	}
	return &ts, nil
}

func (p *Project) oidcTokenConfigObj(ctx context.Context) (*OIDCTokenConfig, diag.Diagnostics) {
	if p.OIDCTokenConfig.IsNull() || p.OIDCTokenConfig.IsUnknown() {
		return nil, nil
	}
	var o OIDCTokenConfig
	diags := p.OIDCTokenConfig.As(ctx, &o, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})
	if diags.HasError() {
		return nil, diags
	}
	return &o, nil
}

func (p *Project) optionsAllowlistObj(ctx context.Context) (*OptionsAllowlist, diag.Diagnostics) {
	if p.OptionsAllowlist.IsNull() || p.OptionsAllowlist.IsUnknown() {
		return nil, nil
	}
	var o OptionsAllowlist
	diags := p.OptionsAllowlist.As(ctx, &o, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})
	if diags.HasError() {
		return nil, diags
	}
	return &o, nil
}

func (p *Project) gitProviderOptionsObj(ctx context.Context) (*GitProviderOptions, diag.Diagnostics) {
	if p.GitProviderOptions.IsNull() || p.GitProviderOptions.IsUnknown() {
		return nil, nil
	}
	var gpo GitProviderOptions
	diags := p.GitProviderOptions.As(ctx, &gpo, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})
	if diags.HasError() {
		return nil, diags
	}
	return &gpo, nil
}

func (g *GitProviderOptions) toUpdateProjectRequest(ctx context.Context) (*client.GitProviderOptions, diag.Diagnostics) {
	if g == nil {
		return nil, nil
	}
	var createDeployments *string
	if !g.CreateDeployments.IsNull() && !g.CreateDeployments.IsUnknown() {
		val := "disabled"
		if g.CreateDeployments.ValueBool() {
			val = "enabled"
		}
		createDeployments = &val
	}
	var disableRepositoryDispatchEvents *bool
	if !g.RepositoryDispatchEvents.IsNull() && !g.RepositoryDispatchEvents.IsUnknown() {
		val := !g.RepositoryDispatchEvents.ValueBool()
		disableRepositoryDispatchEvents = &val
	}
	var consolidated *client.ConsolidatedGitCommitStatus
	if !g.ConsolidatedGitCommitStatus.IsNull() && !g.ConsolidatedGitCommitStatus.IsUnknown() {
		var c ConsolidatedGitCommitStatus
		diags := g.ConsolidatedGitCommitStatus.As(ctx, &c, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})
		if diags.HasError() {
			return nil, diags
		}
		consolidated = &client.ConsolidatedGitCommitStatus{
			Enabled:           c.Enabled.ValueBool(),
			PropagateFailures: c.PropagateFailures.ValueBool(),
		}
	}
	return &client.GitProviderOptions{
		RequireVerifiedCommits:          knownBoolPointer(g.RequireVerifiedCommits),
		CreateDeployments:               createDeployments,
		DisableRepositoryDispatchEvents: disableRepositoryDispatchEvents,
		GitCommitStatus:                 knownBoolPointer(g.GitCommitStatus),
		ConsolidatedGitCommitStatus:     consolidated,
	}, nil
}

func (p *Project) toCreateProjectRequest(ctx context.Context, envs []EnvironmentItem) (req client.CreateProjectRequest, diags diag.Diagnostics) {
	clientEnvs, diags := parseEnvironment(ctx, envs)
	if diags.HasError() {
		return req, diags
	}
	resourceConfig, diags := p.resourceConfig(ctx)
	if diags.HasError() {
		return req, diags
	}
	vercelAuthentication, diags := p.vercelAuthentication(ctx)
	if diags.HasError() {
		return req, diags
	}

	gr, d1 := p.gitRepository(ctx)
	diags.Append(d1...)
	if diags.HasError() {
		return req, diags
	}
	oidc, d2 := p.oidcTokenConfigObj(ctx)
	diags.Append(d2...)
	if diags.HasError() {
		return req, diags
	}

	authentication := vercelAuthentication.toVercelAuthentication()
	if p.ManageDeploymentProtection.Equal(types.BoolValue(false)) {
		authentication = nil
	}
	return client.CreateProjectRequest{
		BuildCommand:                      p.BuildCommand.ValueStringPointer(),
		CommandForIgnoringBuildStep:       p.IgnoreCommand.ValueStringPointer(),
		DevCommand:                        p.DevCommand.ValueStringPointer(),
		EnableAffectedProjectsDeployments: knownBoolPointer(p.EnableAffectedProjectsDeployments),
		EnvironmentVariables:              clientEnvs,
		Framework:                         p.Framework.ValueStringPointer(),
		GitRepository:                     gr.toCreateProjectRequest(),
		InstallCommand:                    p.InstallCommand.ValueStringPointer(),
		Name:                              p.Name.ValueString(),
		OIDCTokenConfig:                   oidc.toCreateProjectRequest(),
		OutputDirectory:                   p.OutputDirectory.ValueStringPointer(),
		PreviewDeploymentSuffix:           p.PreviewDeploymentSuffix.ValueStringPointer(),
		RootDirectory:                     p.RootDirectory.ValueStringPointer(),
		ResourceConfig:                    resourceConfig.toClientResourceConfig(ctx, p.OnDemandConcurrentBuilds, p.BuildMachineType, p.ServerlessFunctionRegion),
		EnablePreviewFeedback:             oneBoolPointer(p.EnablePreviewFeedback, p.PreviewComments),
		EnableProductionFeedback:          knownBoolPointer(p.EnableProductionFeedback),
		VercelAuthentication:              authentication,
		PreviewDeploymentsDisabled:        knownBoolPointer(p.PreviewDeploymentsDisabled),
	}, diags
}

func toSkewProtectionAge(sp types.String) int {
	if sp.IsNull() || sp.IsUnknown() {
		return 0
	}
	var ages = map[string]int{
		"30 minutes": 1800,
		"4 hours":    14400,
		"12 hours":   43200,
		"1 day":      86400,
		"2 days":     172800,
		"7 days":     604800,
	}
	v, ok := ages[sp.ValueString()]
	if !ok {
		// Should not happen due to validation
		return 0
	}
	return v
}

func oneBoolPointer(a, b types.Bool) *bool {
	if !a.IsNull() && !a.IsUnknown() {
		return a.ValueBoolPointer()
	}
	if !b.IsNull() && !b.IsUnknown() {
		return b.ValueBoolPointer()
	}
	return nil
}

func knownBoolPointer(v types.Bool) *bool {
	if !knownBool(v) {
		return nil
	}
	return v.ValueBoolPointer()
}

func knownBool(v types.Bool) bool {
	return !v.IsNull() && !v.IsUnknown()
}

func knownString(v types.String) bool {
	return !v.IsNull() && !v.IsUnknown()
}

func (p *Project) toUpdateProjectRequest(ctx context.Context, oldName string) (req client.UpdateProjectRequest, diags diag.Diagnostics) {
	var name *string = nil
	if oldName != p.Name.ValueString() {
		n := p.Name.ValueString()
		name = &n
	}
	var gc *GitComments
	if !p.GitComments.IsNull() && !p.GitComments.IsUnknown() {
		diags = p.GitComments.As(ctx, &gc, basetypes.ObjectAsOptions{
			UnhandledNullAsEmpty:    true,
			UnhandledUnknownAsEmpty: true,
		})
		if diags.HasError() {
			return req, diags
		}
	}
	resourceConfig, diags := p.resourceConfig(ctx)
	if diags.HasError() {
		return req, diags
	}
	vercelAuthentication, diags := p.vercelAuthentication(ctx)
	if diags.HasError() {
		return req, diags
	}
	pp, d1 := p.passwordProtection(ctx)
	diags.Append(d1...)
	ti, d2 := p.trustedIps(ctx)
	diags.Append(d2...)
	ts, d3 := p.trustedSources(ctx)
	diags.Append(d3...)
	tsReq, d4 := ts.toUpdateProjectRequest(ctx)
	diags.Append(d4...)
	oidc, d5 := p.oidcTokenConfigObj(ctx)
	diags.Append(d5...)
	oal, d6 := p.optionsAllowlistObj(ctx)
	diags.Append(d6...)
	gpo, d7 := p.gitProviderOptionsObj(ctx)
	diags.Append(d7...)
	gpoReq, d8 := gpo.toUpdateProjectRequest(ctx)
	diags.Append(d8...)
	if diags.HasError() {
		return req, diags
	}
	passport, passportDiags := passportUpdate(ctx, p.Passport)
	diags.Append(passportDiags...)
	if diags.HasError() {
		return req, diags
	}
	if p.ManagePassport.Equal(types.BoolValue(false)) {
		passport = nil
	}
	authentication := vercelAuthentication.toVercelAuthentication()
	password := pp.toUpdateProjectRequest()
	trustedIPs := ti.toUpdateProjectRequest()
	authenticationField, passwordField, trustedIPsField := &authentication, &password, &trustedIPs
	if p.ManageDeploymentProtection.Equal(types.BoolValue(false)) {
		authenticationField, passwordField, trustedIPsField = nil, nil, nil
	}
	trustedSourcesField := projectSetting(tsReq)
	if p.ManageTrustedSources.Equal(types.BoolValue(false)) {
		trustedSourcesField = nil
	}
	return client.UpdateProjectRequest{
		Passport:                             passport,
		BuildCommand:                         projectSetting(p.BuildCommand.ValueStringPointer()),
		CommandForIgnoringBuildStep:          projectSetting(p.IgnoreCommand.ValueStringPointer()),
		DevCommand:                           projectSetting(p.DevCommand.ValueStringPointer()),
		Framework:                            projectSetting(p.Framework.ValueStringPointer()),
		InstallCommand:                       projectSetting(p.InstallCommand.ValueStringPointer()),
		Name:                                 name,
		OutputDirectory:                      projectSetting(p.OutputDirectory.ValueStringPointer()),
		PreviewDeploymentSuffix:              projectSetting(p.PreviewDeploymentSuffix.ValueStringPointer()),
		RootDirectory:                        projectSetting(p.RootDirectory.ValueStringPointer()),
		PasswordProtection:                   passwordField,
		VercelAuthentication:                 authenticationField,
		TrustedIps:                           trustedIPsField,
		TrustedSources:                       trustedSourcesField,
		OIDCTokenConfig:                      projectSetting(oidc.toUpdateProjectRequest()),
		OptionsAllowlist:                     projectSetting(oal.toUpdateProjectRequest()),
		AutoExposeSystemEnvVars:              knownBoolPointer(p.AutoExposeSystemEnvVars),
		EnablePreviewFeedback:                oneBoolPointer(p.EnablePreviewFeedback, p.PreviewComments),
		EnableProductionFeedback:             knownBoolPointer(p.EnableProductionFeedback),
		EnableAffectedProjectsDeployments:    knownBoolPointer(p.EnableAffectedProjectsDeployments),
		PreviewDeploymentsDisabled:           knownBoolPointer(p.PreviewDeploymentsDisabled),
		AutoAssignCustomDomains:              knownBoolPointer(p.AutoAssignCustomDomains),
		GitLFS:                               knownBoolPointer(p.GitLFS),
		ServerlessFunctionZeroConfigFailover: knownBoolPointer(p.FunctionFailover),
		CustomerSupportCodeVisibility:        knownBoolPointer(p.CustomerSuccessCodeVisibility),
		ProtectedSourcemaps:                  knownBoolPointer(p.ProtectedSourcemaps),
		GitForkProtection:                    knownBoolPointer(p.GitForkProtection),
		ProductionDeploymentsFastLane:        knownBoolPointer(p.PrioritiseProductionBuilds),
		DirectoryListing:                     knownBoolPointer(p.DirectoryListing),
		SkewProtectionMaxAge:                 intPointer(toSkewProtectionAge(p.SkewProtection)),
		GitComments:                          gc.toUpdateProjectRequest(),
		GitProviderOptions:                   gpoReq,
		ResourceConfig:                       resourceConfig.toClientResourceConfig(ctx, p.OnDemandConcurrentBuilds, p.BuildMachineType, p.ServerlessFunctionRegion),
		NodeVersion:                          p.NodeVersion.ValueString(),
	}, nil
}

// toUpdateProjectRequestAfterCreation leaves unset trusted sources and options allowlist out of the
// update that follows a create: a new project has neither, and sending an explicit null still
// needs the permission to update them, which an OIDC access token may not have.
func (p *Project) toUpdateProjectRequestAfterCreation(ctx context.Context, oldName string) (client.UpdateProjectRequest, diag.Diagnostics) {
	req, diags := p.toUpdateProjectRequest(ctx, oldName)
	if p.TrustedSources.IsNull() || p.TrustedSources.IsUnknown() {
		req.TrustedSources = nil
	}
	if p.OptionsAllowlist.IsNull() || p.OptionsAllowlist.IsUnknown() {
		req.OptionsAllowlist = nil
	}
	return req, diags
}

// EnvironmentItem reflects the state terraform stores internally for a project's environment variable.
type EnvironmentItem struct {
	Target               types.Set    `tfsdk:"target"`
	CustomEnvironmentIDs types.Set    `tfsdk:"custom_environment_ids"`
	GitBranch            types.String `tfsdk:"git_branch"`
	Key                  types.String `tfsdk:"key"`
	Value                types.String `tfsdk:"value"`
	ID                   types.String `tfsdk:"id"`
	Sensitive            types.Bool   `tfsdk:"sensitive"`
	Visibility           types.String `tfsdk:"visibility"`
	Comment              types.String `tfsdk:"comment"`
}

func (e EnvironmentItem) isExplicitlyNonSensitive() bool {
	return !e.Sensitive.IsNull() && !e.Sensitive.IsUnknown() && !e.Sensitive.ValueBool()
}

func (e EnvironmentItem) isSensitive() bool {
	return !e.isExplicitlyNonSensitive()
}

func (e *EnvironmentItem) equal(other *EnvironmentItem) bool {
	return e.Key.ValueString() == other.Key.ValueString() &&
		e.Value.ValueString() == other.Value.ValueString() &&
		e.Target.Equal(other.Target) &&
		e.CustomEnvironmentIDs.Equal(other.CustomEnvironmentIDs) &&
		e.GitBranch.ValueString() == other.GitBranch.ValueString() &&
		e.isSensitive() == other.isSensitive() &&
		e.Visibility.Equal(other.Visibility) &&
		e.Comment.ValueString() == other.Comment.ValueString()
}

func (e *EnvironmentItem) toAttrValue() attr.Value {
	return types.ObjectValueMust(envVariableElemType.AttrTypes, map[string]attr.Value{
		"id":                     e.ID,
		"key":                    e.Key,
		"value":                  e.Value,
		"target":                 e.Target,
		"custom_environment_ids": e.CustomEnvironmentIDs,
		"git_branch":             e.GitBranch,
		"sensitive":              types.BoolValue(e.isSensitive()),
		"visibility":             e.Visibility,
		"comment":                e.Comment,
	})
}

func (e *EnvironmentItem) toEnvironmentVariableRequest(ctx context.Context) (req client.EnvironmentVariableRequest, diags diag.Diagnostics) {
	var target []string
	diags = e.Target.ElementsAs(ctx, &target, true)
	if diags.HasError() {
		return req, diags
	}
	var customEnvironmentIDs []string
	diags = e.CustomEnvironmentIDs.ElementsAs(ctx, &customEnvironmentIDs, true)
	if diags.HasError() {
		return req, diags
	}

	envVariableType, visibility, diags := resolveEnvVarTypeAndVisibility(e.Sensitive, e.Visibility)
	if diags.HasError() {
		return req, diags
	}

	return client.EnvironmentVariableRequest{
		Key:                  e.Key.ValueString(),
		Value:                e.Value.ValueString(),
		Target:               target,
		CustomEnvironmentIDs: customEnvironmentIDs,
		GitBranch:            e.GitBranch.ValueStringPointer(),
		Type:                 envVariableType,
		Visibility:           visibility,
		Comment:              e.Comment.ValueString(),
	}, nil
}

type DeployHook struct {
	Name types.String `tfsdk:"name"`
	Ref  types.String `tfsdk:"ref"`
	URL  types.String `tfsdk:"url"`
	ID   types.String `tfsdk:"id"`
}

// GitRepository reflects the state terraform stores internally for a nested git_repository block on a project resource.
type GitRepository struct {
	Type             types.String `tfsdk:"type"`
	Repo             types.String `tfsdk:"repo"`
	ProductionBranch types.String `tfsdk:"production_branch"`
	DeployHooks      types.Set    `tfsdk:"deploy_hooks"`
}

func (g *GitRepository) isDifferentRepo(other *GitRepository) bool {
	if g == nil && other == nil {
		return false
	}

	if g == nil || other == nil {
		return true
	}

	return g.Repo.ValueString() != other.Repo.ValueString() || g.Type.ValueString() != other.Type.ValueString()
}

func (g *GitRepository) toCreateProjectRequest() *client.GitRepository {
	if g == nil {
		return nil
	}
	return &client.GitRepository{
		Type: g.Type.ValueString(),
		Repo: g.Repo.ValueString(),
	}
}

func toApiDeploymentProtectionType(dt types.String) string {
	switch dt {
	case types.StringValue("standard_protection"):
		return "prod_deployment_urls_and_all_previews"
	case types.StringValue("standard_protection_new"):
		return "all_except_custom_domains"
	case types.StringValue("all_deployments"):
		return "all"
	case types.StringValue("only_preview_deployments"):
		return "preview"
	case types.StringValue("only_production_deployments"):
		return "production"
	default:
		return dt.ValueString()
	}
}

func fromApiDeploymentProtectionType(dt string) types.String {
	switch dt {
	case "prod_deployment_urls_and_all_previews":
		return types.StringValue("standard_protection")
	case "all_except_custom_domains":
		return types.StringValue("standard_protection_new")
	case "all":
		return types.StringValue("all_deployments")
	case "preview":
		return types.StringValue("only_preview_deployments")
	case "production":
		return types.StringValue("only_production_deployments")
	default:
		return types.StringValue(dt)
	}
}

func (p *PasswordProtectionWithPassword) toUpdateProjectRequest() *client.PasswordProtectionWithPassword {
	if p == nil {
		return nil
	}

	return &client.PasswordProtectionWithPassword{
		DeploymentType: toApiDeploymentProtectionType(p.DeploymentType),
		Password:       p.Password.ValueString(),
	}
}

func toApiTrustedIpProtectionMode(dt types.String) string {
	switch dt {
	case types.StringValue("trusted_ip_required"):
		return "additional"
	case types.StringValue("trusted_ip_optional"):
		return "exclusive"
	default:
		return dt.ValueString()
	}
}

func fromApiTrustedIpProtectionMode(dt string) types.String {
	switch dt {
	case "additional":
		return types.StringValue("trusted_ip_required")
	case "exclusive":
		return types.StringValue("trusted_ip_optional")
	default:
		return types.StringValue(dt)
	}
}

func (t *TrustedIps) toUpdateProjectRequest() *client.TrustedIps {
	if t == nil {
		return nil
	}

	var addresses = []client.TrustedIpAddress{}
	for _, address := range t.Addresses {
		addresses = append(addresses, client.TrustedIpAddress{
			Value: address.Value.ValueString(),
			Note:  address.Note.ValueStringPointer(),
		})
	}

	return &client.TrustedIps{
		Addresses:      addresses,
		DeploymentType: toApiDeploymentProtectionType(t.DeploymentType),
		ProtectionMode: toApiTrustedIpProtectionMode(t.ProtectionMode),
	}
}

func (t *TrustedSources) toUpdateProjectRequest(ctx context.Context) (*client.TrustedSources, diag.Diagnostics) {
	if t == nil {
		return nil, nil
	}

	out := &client.TrustedSources{}
	if !t.Projects.IsNull() && !t.Projects.IsUnknown() {
		var projects []TrustedSourcesProject
		diags := t.Projects.ElementsAs(ctx, &projects, false)
		if diags.HasError() {
			return nil, diags
		}
		out.Projects = make(map[string]client.TrustedSourcesProject, len(projects))
		for _, project := range projects {
			projectID := project.ProjectID.ValueString()
			if _, exists := out.Projects[projectID]; exists {
				var diags diag.Diagnostics
				diags.AddError(
					"Duplicate Trusted Sources Project",
					fmt.Sprintf("The trusted_sources.projects set contains more than one entry for project_id %q. Use a single entry per trusted project.", projectID),
				)
				return nil, diags
			}

			var customAllow []client.TrustedSourcesAccessRule
			if !project.CustomAllow.IsNull() && !project.CustomAllow.IsUnknown() {
				var rules []TrustedSourcesAccessRule
				diags = project.CustomAllow.ElementsAs(ctx, &rules, false)
				if diags.HasError() {
					return nil, diags
				}
				customAllow = make([]client.TrustedSourcesAccessRule, 0, len(rules))
				for _, rule := range rules {
					from, d := trustedSourcesEnvMatcherToClient(ctx, rule.From)
					diags.Append(d...)
					to, d := trustedSourcesEnvMatcherToClient(ctx, rule.To)
					diags.Append(d...)
					if diags.HasError() {
						return nil, diags
					}
					customAllow = append(customAllow, client.TrustedSourcesAccessRule{
						From: from,
						To:   to,
					})
				}
			}

			out.Projects[projectID] = client.TrustedSourcesProject{
				Label:       project.Label.ValueStringPointer(),
				CustomAllow: customAllow,
			}
		}
	}

	if !t.ExternalSources.IsNull() && !t.ExternalSources.IsUnknown() {
		var externalSources []TrustedSourcesExternalSource
		diags := t.ExternalSources.ElementsAs(ctx, &externalSources, false)
		if diags.HasError() {
			return nil, diags
		}
		out.OIDCProviders = map[string][]client.TrustedSourcesOIDCProvider{}
		for _, externalSource := range externalSources {
			to, d := trustedSourcesEnvMatcherToClient(ctx, externalSource.To)
			diags.Append(d...)
			claims, d := trustedSourcesClaimsToClient(ctx, externalSource.Claims)
			diags.Append(d...)
			if diags.HasError() {
				return nil, diags
			}
			issuer := externalSource.Issuer.ValueString()
			out.OIDCProviders[issuer] = append(out.OIDCProviders[issuer], client.TrustedSourcesOIDCProvider{
				TrustedSourcesTargetAccess: client.TrustedSourcesTargetAccess{To: to},
				Label:                      externalSource.Label.ValueStringPointer(),
				Claims:                     claims,
			})
		}
	}

	return out, nil
}

func trustedSourcesEnvMatcherToClient(ctx context.Context, value types.Object) (client.TrustedSourcesEnvMatcher, diag.Diagnostics) {
	var matcher TrustedSourcesEnvMatcher
	diags := value.As(ctx, &matcher, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})
	if diags.HasError() {
		return client.TrustedSourcesEnvMatcher{}, diags
	}

	var slugs []string
	if !matcher.Slugs.IsNull() && !matcher.Slugs.IsUnknown() {
		diags = matcher.Slugs.ElementsAs(ctx, &slugs, false)
		if diags.HasError() {
			return client.TrustedSourcesEnvMatcher{}, diags
		}
	}

	return client.TrustedSourcesEnvMatcher{
		Slugs:  slugs,
		Preset: matcher.Preset.ValueStringPointer(),
	}, nil
}

func trustedSourcesClaimsToClient(ctx context.Context, claims types.Map) (client.TrustedSourcesClaims, diag.Diagnostics) {
	out := client.TrustedSourcesClaims{}
	if claims.IsNull() || claims.IsUnknown() {
		return out, nil
	}

	for name, value := range claims.Elements() {
		valuesSet, ok := value.(types.Set)
		if !ok {
			var diags diag.Diagnostics
			diags.AddError(
				"Invalid Trusted Sources claims",
				fmt.Sprintf("Expected claim %q to be a set of strings, got %T.", name, value),
			)
			return nil, diags
		}

		var values []string
		diags := valuesSet.ElementsAs(ctx, &values, false)
		if diags.HasError() {
			return nil, diags
		}
		out[name] = values
	}

	return out, nil
}

type OIDCTokenConfig struct {
	IssuerMode types.String `tfsdk:"issuer_mode"`
}

func (o *OIDCTokenConfig) toCreateProjectRequest() *client.OIDCTokenConfig {
	if o == nil {
		return nil
	}

	return &client.OIDCTokenConfig{
		IssuerMode: o.IssuerMode.ValueString(),
	}
}

func (o *OIDCTokenConfig) toUpdateProjectRequest() *client.OIDCTokenConfig {
	if o == nil {
		// No block provided; do not update OIDC token config
		return nil
	}

	return &client.OIDCTokenConfig{
		IssuerMode: o.IssuerMode.ValueString(),
	}
}

var resourceConfigAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"function_default_cpu_type": types.StringType,
		"function_default_timeout":  types.Int64Type,
		"function_default_regions":  types.SetType{ElemType: types.StringType},
		"fluid":                     types.BoolType,
	},
}

var vercelAuthenticationAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"deployment_type": types.StringType,
	},
}

var gitRepositoryAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"type":              types.StringType,
		"repo":              types.StringType,
		"production_branch": types.StringType,
		"deploy_hooks":      types.SetType{ElemType: deployHookType},
	},
}

var passwordProtectionWithPasswordAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"deployment_type": types.StringType,
		"password":        types.StringType,
	},
}

var trustedIpAddressAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"value": types.StringType,
		"note":  types.StringType,
	},
}

var trustedIpsAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"deployment_type": types.StringType,
		"protection_mode": types.StringType,
		"addresses":       types.SetType{ElemType: trustedIpAddressAttrType},
	},
}

var trustedSourcesClaimValuesType = types.SetType{ElemType: types.StringType}

var trustedSourcesEnvMatcherAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"slugs":  types.SetType{ElemType: types.StringType},
		"preset": types.StringType,
	},
}

var trustedSourcesAccessRuleAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"from": trustedSourcesEnvMatcherAttrType,
		"to":   trustedSourcesEnvMatcherAttrType,
	},
}

var trustedSourcesProjectAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"project_id":   types.StringType,
		"label":        types.StringType,
		"custom_allow": types.SetType{ElemType: trustedSourcesAccessRuleAttrType},
	},
}

var trustedSourcesExternalSourceAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"issuer": types.StringType,
		"label":  types.StringType,
		"to":     trustedSourcesEnvMatcherAttrType,
		"claims": types.MapType{ElemType: trustedSourcesClaimValuesType},
	},
}

var trustedSourcesAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"projects":         types.SetType{ElemType: trustedSourcesProjectAttrType},
		"external_sources": types.SetType{ElemType: trustedSourcesExternalSourceAttrType},
	},
}

var oidcTokenConfigAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"issuer_mode": types.StringType,
	},
}

var optionsAllowlistPathAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"value": types.StringType,
	},
}

var optionsAllowlistAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"paths": types.SetType{ElemType: optionsAllowlistPathAttrType},
	},
}

var consolidatedGitCommitStatusAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"enabled":            types.BoolType,
		"propagate_failures": types.BoolType,
	},
}

var gitProviderOptionsAttrType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"require_verified_commits":       types.BoolType,
		"create_deployments":             types.BoolType,
		"repository_dispatch_events":     types.BoolType,
		"git_commit_status":              types.BoolType,
		"consolidated_git_commit_status": consolidatedGitCommitStatusAttrType,
	},
}

type GitProviderOptions struct {
	RequireVerifiedCommits      types.Bool   `tfsdk:"require_verified_commits"`
	CreateDeployments           types.Bool   `tfsdk:"create_deployments"`
	RepositoryDispatchEvents    types.Bool   `tfsdk:"repository_dispatch_events"`
	GitCommitStatus             types.Bool   `tfsdk:"git_commit_status"`
	ConsolidatedGitCommitStatus types.Object `tfsdk:"consolidated_git_commit_status"`
}

type ConsolidatedGitCommitStatus struct {
	Enabled           types.Bool `tfsdk:"enabled"`
	PropagateFailures types.Bool `tfsdk:"propagate_failures"`
}

type ResourceConfig struct {
	FunctionDefaultCPUType types.String `tfsdk:"function_default_cpu_type"`
	FunctionDefaultTimeout types.Int64  `tfsdk:"function_default_timeout"`
	FunctionDefaultRegions types.Set    `tfsdk:"function_default_regions"`
	Fluid                  types.Bool   `tfsdk:"fluid"`
}

func (p *Project) resourceConfig(ctx context.Context) (rc *ResourceConfig, diags diag.Diagnostics) {
	diags = p.ResourceConfig.As(ctx, &rc, basetypes.ObjectAsOptions{
		UnhandledNullAsEmpty:    true,
		UnhandledUnknownAsEmpty: true,
	})
	return rc, diags
}

func (p *Project) vercelAuthentication(ctx context.Context) (va *VercelAuthentication, diags diag.Diagnostics) {
	diags = p.VercelAuthentication.As(ctx, &va, basetypes.ObjectAsOptions{
		UnhandledNullAsEmpty:    true,
		UnhandledUnknownAsEmpty: true,
	})
	return va, diags
}

func (v *VercelAuthentication) toVercelAuthentication() *client.VercelAuthentication {
	if v == nil {
		return nil
	}

	return &client.VercelAuthentication{
		DeploymentType: toApiDeploymentProtectionType(v.DeploymentType),
	}
}

func (r *ResourceConfig) toClientResourceConfig(ctx context.Context, onDemandConcurrentBuilds types.Bool, buildMachineType types.String, serverlessFunctionRegion types.String) *client.ResourceConfig {
	var resourceConfig *client.ResourceConfig = nil
	if r != nil {
		resourceConfig = &client.ResourceConfig{}
	}
	if r != nil && !r.FunctionDefaultCPUType.IsUnknown() && !r.FunctionDefaultCPUType.IsNull() {
		resourceConfig.FunctionDefaultMemoryType = r.FunctionDefaultCPUType.ValueStringPointer()
	}
	if r != nil && !r.FunctionDefaultTimeout.IsUnknown() && !r.FunctionDefaultTimeout.IsNull() {
		resourceConfig.FunctionDefaultTimeout = r.FunctionDefaultTimeout.ValueInt64Pointer()
	}
	if r != nil && !r.FunctionDefaultRegions.IsUnknown() && !r.FunctionDefaultRegions.IsNull() {
		var regions []string
		r.FunctionDefaultRegions.ElementsAs(ctx, &regions, false)
		resourceConfig.FunctionDefaultRegions = regions
	} else if !serverlessFunctionRegion.IsUnknown() && !serverlessFunctionRegion.IsNull() {
		if resourceConfig == nil {
			resourceConfig = &client.ResourceConfig{}
		}
		resourceConfig.FunctionDefaultRegions = []string{serverlessFunctionRegion.ValueString()}
	}
	if r != nil && !r.Fluid.IsUnknown() && !r.Fluid.IsNull() {
		resourceConfig.Fluid = r.Fluid.ValueBoolPointer()
	}
	if !onDemandConcurrentBuilds.IsUnknown() && !onDemandConcurrentBuilds.IsNull() {
		if resourceConfig == nil {
			resourceConfig = &client.ResourceConfig{}
		}
		resourceConfig.ElasticConcurrencyEnabled = onDemandConcurrentBuilds.ValueBoolPointer()
	}
	// The API rejects an explicit `buildMachineType: ""` (allowed values are
	// null, "enhanced", "turbo", "standard", "elastic"). Adopted projects
	// can land in state with an empty string when the API returned no
	// value, so only forward concrete, non-empty values. The "elastic" case
	// goes through `buildMachineType` too — the API treats that value as
	// the elastic-mode trigger and writes `buildMachineSelection: "elastic"`
	// itself; it ignores `buildMachineSelection` from the request body.
	if !buildMachineType.IsUnknown() && !buildMachineType.IsNull() && buildMachineType.ValueString() != "" {
		if resourceConfig == nil {
			resourceConfig = &client.ResourceConfig{}
		}
		resourceConfig.BuildMachineType = buildMachineType.ValueStringPointer()
	}
	return resourceConfig
}

func (t *OptionsAllowlist) toUpdateProjectRequest() *client.OptionsAllowlist {
	if t == nil {
		return nil
	}

	var paths = []client.OptionsAllowlistPath{}
	for _, path := range t.Paths {
		paths = append(paths, client.OptionsAllowlistPath{
			Value: path.Value.ValueString(),
		})
	}

	return &client.OptionsAllowlist{
		Paths: paths,
	}
}

/*
* In the Vercel API the following fields are coerced to null during project creation

* This causes an issue when they are specified, but falsy, as the
* terraform configuration explicitly sets a value for them, but the Vercel
* API returns a different value. This causes an inconsistent plan error.

* We avoid this issue by choosing to use values from the terraform state,
* but only if they are _explicitly stated_ *and* they are _falsy_ values
* *and* the response value was null. This is important as drift detection
* would fail to work if the value was always selected, so this is as stringent
* as possible to allow drift-detection in the majority of scenarios.

* This is implemented in the below uncoerceString and uncoerceBool functions.
 */
type projectCoercedFields struct {
	BuildCommand                      types.String
	DevCommand                        types.String
	InstallCommand                    types.String
	OutputDirectory                   types.String
	PublicSource                      types.Bool
	EnableAffectedProjectsDeployments types.Bool
}

func (p *Project) coercedFields() projectCoercedFields {
	return projectCoercedFields{
		BuildCommand:                      p.BuildCommand,
		DevCommand:                        p.DevCommand,
		InstallCommand:                    p.InstallCommand,
		OutputDirectory:                   p.OutputDirectory,
		PublicSource:                      p.PublicSource,
		EnableAffectedProjectsDeployments: p.EnableAffectedProjectsDeployments,
	}
}

func uncoerceString(plan, res types.String) types.String {
	if plan.ValueString() == "" && !plan.IsNull() && res.IsNull() {
		return plan
	}
	return res
}
func uncoerceBool(plan, res types.Bool) types.Bool {
	if knownBool(plan) && !plan.ValueBool() && res.IsNull() {
		return plan
	}
	return res
}

var envVariableElemType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"key":   types.StringType,
		"value": types.StringType,
		"target": types.SetType{
			ElemType: types.StringType,
		},
		"custom_environment_ids": types.SetType{
			ElemType: types.StringType,
		},
		"git_branch": types.StringType,
		"id":         types.StringType,
		"sensitive":  types.BoolType,
		"visibility": types.StringType,
		"comment":    types.StringType,
	},
}

var gitCommentsAttrTypes = map[string]attr.Type{
	"on_commit":       types.BoolType,
	"on_pull_request": types.BoolType,
}

func isSameStringSet(a []string, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, v := range a {
		if !contains(b, v) {
			return false
		}
	}
	return true
}

var deployHookType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"name": types.StringType,
		"ref":  types.StringType,
		"url":  types.StringType,
		"id":   types.StringType,
	},
}

type deployHook struct {
	Name string `tfsdk:"name"`
	Ref  string `tfsdk:"ref"`
	URL  string `tfsdk:"url"`
	ID   string `tfsdk:"id"`
}

func fromSkewProtectionMaxAge(sp int) types.String {
	if sp == 0 {
		return types.StringNull()
	}
	var ages = map[int]string{
		1800:   "30 minutes",
		14400:  "4 hours",
		43200:  "12 hours",
		86400:  "1 day",
		172800: "2 days",
		604800: "7 days",
	}
	v, ok := ages[sp]
	if !ok {
		return types.StringValue(fmt.Sprintf("unknown - %d seconds", sp))
	}
	return types.StringValue(v)
}

// listInlineEnvironment lists environment variables only when the deprecated inline
// `environment` attribute is in use: convertResponseToProject discards the list
// otherwise, and the list is decrypted, so fetching it needs secret-read permission.
func (r *projectResource) listInlineEnvironment(ctx context.Context, model Project, projectID, teamID string) ([]client.EnvironmentVariable, error) {
	if model.Environment.IsNull() {
		return nil, nil
	}
	return r.client.GetEnvironmentVariables(ctx, projectID, teamID)
}

func convertResponseToProject(ctx context.Context, response client.ProjectResponse, plan Project, environmentVariables []client.EnvironmentVariable) (Project, error) {
	project, err := convertProjectResponse(ctx, response, plan, environmentVariables)
	sources := response.TrustedSources
	if err != nil || project.TrustedSources.IsNull() ||
		sources == nil || sources.EnableVercelCiSameRepository == nil ||
		len(sources.Projects) != 0 || len(sources.OIDCProviders) != 0 {
		return project, err
	}

	// The API keeps the CI flag when clearing the inline sources. A flag-only
	// response also looks the same after applying an explicitly empty object.
	project.TrustedSources = types.ObjectNull(trustedSourcesAttrType.AttrTypes)
	if plan.TrustedSources.IsNull() || plan.TrustedSources.IsUnknown() {
		return project, nil
	}
	for _, value := range plan.TrustedSources.Attributes() {
		set, ok := value.(types.Set)
		if !ok || set.IsUnknown() || len(set.Elements()) != 0 {
			return project, nil
		}
	}
	project.TrustedSources = plan.TrustedSources
	return project, nil
}

func convertManagedProjectResponse(ctx context.Context, response client.ProjectResponse, project Project, environmentVariables []client.EnvironmentVariable) (Project, error) {
	// Old provider versions left Origin links out of state. Keep untracked links
	// out of resource state until configured or imported so an upgrade cannot unlink them.
	if project.GitRepository.IsNull() && response.Link != nil && response.Link.Type == client.GitProviderCursorOrigin {
		response.Link = nil
	}
	return convertResponseToProject(ctx, response, project, environmentVariables)
}

func convertProjectResponse(ctx context.Context, response client.ProjectResponse, plan Project, environmentVariables []client.EnvironmentVariable) (Project, error) {
	fields := plan.coercedFields()

	// Decode planned git repository to know whether to populate deploy hooks
	planGit, _ := plan.gitRepository(ctx)

	gitRepoObj := types.ObjectNull(gitRepositoryAttrType.AttrTypes)
	if repo := response.Repository(); repo != nil {
		deployHooks := types.SetNull(deployHookType)
		if planGit != nil && !planGit.DeployHooks.IsNull() {
			// A nil slice becomes null, which would disagree with a configured empty set.
			dh := make([]deployHook, 0, len(repo.DeployHooks))
			for _, h := range repo.DeployHooks {
				dh = append(dh, deployHook{
					Name: h.Name,
					Ref:  h.Ref,
					URL:  h.URL,
					ID:   h.ID,
				})
			}
			h, diags := types.SetValueFrom(ctx, deployHookType, dh)
			if diags.HasError() {
				return Project{}, fmt.Errorf("error reading project deploy hooks: %s - %s", diags[0].Summary(), diags[0].Detail())
			}
			deployHooks = h
		}
		prodBranch := types.StringNull()
		if repo.ProductionBranch != nil {
			prodBranch = types.StringValue(*repo.ProductionBranch)
		}
		gitRepoObj = types.ObjectValueMust(gitRepositoryAttrType.AttrTypes, map[string]attr.Value{
			"type":              types.StringValue(repo.Type),
			"repo":              types.StringValue(repo.Repo),
			"production_branch": prodBranch,
			"deploy_hooks":      deployHooks,
		})
	}

	// Password protection
	passwordObj := types.ObjectNull(passwordProtectionWithPasswordAttrType.AttrTypes)
	if response.PasswordProtection != nil {
		// preserve password if present in plan
		plannedPP, _ := plan.passwordProtection(ctx)
		pass := types.StringValue("")
		if plannedPP != nil {
			pass = plannedPP.Password
		}
		passwordObj = types.ObjectValueMust(passwordProtectionWithPasswordAttrType.AttrTypes, map[string]attr.Value{
			"password":        pass,
			"deployment_type": fromApiDeploymentProtectionType(response.PasswordProtection.DeploymentType),
		})
	}

	if plan.ManageDeploymentProtection.Equal(types.BoolValue(false)) {
		passwordObj = types.ObjectNull(passwordProtectionWithPasswordAttrType.AttrTypes)
	}
	// Vercel auth
	va := types.ObjectValueMust(vercelAuthenticationAttrType.AttrTypes, map[string]attr.Value{
		"deployment_type": types.StringValue("none"),
	})
	if response.VercelAuthentication != nil {
		va = types.ObjectValueMust(vercelAuthenticationAttrType.AttrTypes, map[string]attr.Value{
			"deployment_type": fromApiDeploymentProtectionType(response.VercelAuthentication.DeploymentType),
		})
	}

	// Trusted IPs
	trustedIpsObj := types.ObjectNull(trustedIpsAttrType.AttrTypes)
	if response.TrustedIps != nil {
		// addresses set
		addrVals := make([]attr.Value, 0, len(response.TrustedIps.Addresses))
		for _, address := range response.TrustedIps.Addresses {
			note := types.StringNull()
			if address.Note != nil {
				note = types.StringValue(*address.Note)
			}
			addrVals = append(addrVals, types.ObjectValueMust(trustedIpAddressAttrType.AttrTypes, map[string]attr.Value{
				"value": types.StringValue(address.Value),
				"note":  note,
			}))
		}
		trustedIpsObj = types.ObjectValueMust(trustedIpsAttrType.AttrTypes, map[string]attr.Value{
			"deployment_type": fromApiDeploymentProtectionType(response.TrustedIps.DeploymentType),
			"protection_mode": fromApiTrustedIpProtectionMode(response.TrustedIps.ProtectionMode),
			"addresses":       types.SetValueMust(trustedIpAddressAttrType, addrVals),
		})
	}

	if plan.ManageDeploymentProtection.Equal(types.BoolValue(false)) {
		trustedIpsObj = types.ObjectNull(trustedIpsAttrType.AttrTypes)
	}
	// Trusted Sources
	trustedSourcesObj := types.ObjectNull(trustedSourcesAttrType.AttrTypes)
	if response.TrustedSources != nil && !plan.ManageTrustedSources.Equal(types.BoolValue(false)) {
		trustedSourcesObj = trustedSourcesObjectFromResponse(*response.TrustedSources)
	}

	// OIDC token config
	oidcObj := types.ObjectValueMust(oidcTokenConfigAttrType.AttrTypes, map[string]attr.Value{
		"issuer_mode": types.StringValue("team"),
	})
	if response.OIDCTokenConfig != nil {
		oidcObj = types.ObjectValueMust(oidcTokenConfigAttrType.AttrTypes, map[string]attr.Value{
			"issuer_mode": types.StringValue(response.OIDCTokenConfig.IssuerMode),
		})
	}

	resourceConfig := projectResourceConfigFromResponse(response)

	// Options allowlist
	oalObj := types.ObjectNull(optionsAllowlistAttrType.AttrTypes)
	if response.OptionsAllowlist != nil {
		paths := make([]attr.Value, 0, len(response.OptionsAllowlist.Paths))
		for _, pth := range response.OptionsAllowlist.Paths {
			paths = append(paths, types.ObjectValueMust(optionsAllowlistPathAttrType.AttrTypes, map[string]attr.Value{
				"value": types.StringValue(pth.Value),
			}))
		}
		oalObj = types.ObjectValueMust(optionsAllowlistAttrType.AttrTypes, map[string]attr.Value{
			"paths": types.SetValueMust(optionsAllowlistPathAttrType, paths),
		})
	}

	var env []attr.Value
	for _, e := range environmentVariables {
		var targetValue attr.Value
		if len(e.Target) > 0 {
			target := make([]attr.Value, 0, len(e.Target))
			for _, t := range e.Target {
				target = append(target, types.StringValue(t))
			}
			targetValue = types.SetValueMust(types.StringType, target)
		} else {
			targetValue = types.SetNull(types.StringType)
		}

		var customEnvIDsValue attr.Value
		if len(e.CustomEnvironmentIDs) > 0 {
			customEnvIDs := make([]attr.Value, 0, len(e.CustomEnvironmentIDs))
			for _, c := range e.CustomEnvironmentIDs {
				customEnvIDs = append(customEnvIDs, types.StringValue(c))
			}
			customEnvIDsValue = types.SetValueMust(types.StringType, customEnvIDs)
		} else {
			customEnvIDsValue = types.SetNull(types.StringType)
		}
		value := types.StringValue(e.Value)
		if e.Type == "sensitive" {
			value = types.StringNull()
			environment, err := plan.environment(ctx)
			if err != nil {
				return Project{}, fmt.Errorf("error reading project environment variables: %s", err)
			}
			for _, p := range environment {
				var target []string
				diags := p.Target.ElementsAs(ctx, &target, true)
				if diags.HasError() {
					return Project{}, fmt.Errorf("error reading project environment variables: %s", diags)
				}
				var customEnvironmentIDs []string
				diags = p.CustomEnvironmentIDs.ElementsAs(ctx, &customEnvironmentIDs, true)
				if diags.HasError() {
					return Project{}, fmt.Errorf("error reading project environment variables: %s", diags)
				}
				if p.Key.ValueString() == e.Key && isSameStringSet(target, e.Target) && isSameStringSet(customEnvironmentIDs, e.CustomEnvironmentIDs) && strPtrEqual(p.GitBranch.ValueStringPointer(), e.GitBranch) {
					value = p.Value
					break
				}
			}
		}

		env = append(env, types.ObjectValueMust(envVariableElemType.AttrTypes, map[string]attr.Value{
			"key":                    types.StringValue(e.Key),
			"value":                  value,
			"target":                 targetValue,
			"custom_environment_ids": customEnvIDsValue,
			"git_branch":             types.StringPointerValue(e.GitBranch),
			"id":                     types.StringValue(e.ID),
			"sensitive":              types.BoolValue(e.Type == "sensitive"),
			"visibility":             envVarVisibilityFromResponse(e.Type, e.Visibility),
			"comment":                types.StringValue(e.Comment),
		}))
	}

	environmentEntry := types.SetValueMust(envVariableElemType, env)
	if plan.Environment.IsNull() {
		environmentEntry = types.SetNull(envVariableElemType)
	}

	gitComments := types.ObjectNull(gitCommentsAttrTypes)
	if response.GitComments != nil {
		var diags diag.Diagnostics
		gitComments, diags = types.ObjectValueFrom(ctx, gitCommentsAttrTypes, &GitComments{
			OnPullRequest: types.BoolValue(response.GitComments.OnPullRequest),
			OnCommit:      types.BoolValue(response.GitComments.OnCommit),
		})
		if diags.HasError() {
			return Project{}, fmt.Errorf("error reading project git comments: %s - %s", diags[0].Summary(), diags[0].Detail())
		}
	}

	gitProviderOptions := types.ObjectNull(gitProviderOptionsAttrType.AttrTypes)
	if response.GitProviderOptions != nil {
		createDeployments := types.BoolNull()
		if response.GitProviderOptions.CreateDeployments != nil {
			createDeployments = types.BoolValue(*response.GitProviderOptions.CreateDeployments == "enabled")
		}
		repositoryDispatchEvents := types.BoolNull()
		if response.GitProviderOptions.DisableRepositoryDispatchEvents != nil {
			repositoryDispatchEvents = types.BoolValue(!*response.GitProviderOptions.DisableRepositoryDispatchEvents)
		}
		consolidated := types.ObjectNull(consolidatedGitCommitStatusAttrType.AttrTypes)
		if response.GitProviderOptions.ConsolidatedGitCommitStatus != nil {
			consolidated = types.ObjectValueMust(consolidatedGitCommitStatusAttrType.AttrTypes, map[string]attr.Value{
				"enabled":            types.BoolValue(response.GitProviderOptions.ConsolidatedGitCommitStatus.Enabled),
				"propagate_failures": types.BoolValue(response.GitProviderOptions.ConsolidatedGitCommitStatus.PropagateFailures),
			})
		}
		gitProviderOptions = types.ObjectValueMust(gitProviderOptionsAttrType.AttrTypes, map[string]attr.Value{
			"require_verified_commits":       types.BoolPointerValue(response.GitProviderOptions.RequireVerifiedCommits),
			"create_deployments":             createDeployments,
			"repository_dispatch_events":     repositoryDispatchEvents,
			"git_commit_status":              types.BoolPointerValue(response.GitProviderOptions.GitCommitStatus),
			"consolidated_git_commit_status": consolidated,
		})
	}

	serverlessFunctionRegion := types.StringNull()
	if !plan.ServerlessFunctionRegion.IsNull() && !plan.ServerlessFunctionRegion.IsUnknown() {
		serverlessFunctionRegion = types.StringPointerValue(response.ServerlessFunctionRegion)
	}

	// Read the configured override. An unset override inherits Vercel's
	// default, which is not necessarily false.
	functionFailover := response.ServerlessFunctionZeroConfigFailover
	if response.ResourceConfig != nil {
		functionFailover = response.ResourceConfig.FunctionZeroConfigFailover
	}

	onDemandConcurrentBuilds := types.BoolNull()
	buildMachineType := types.StringNull()
	if response.ResourceConfig != nil {
		onDemandConcurrentBuilds = types.BoolValue(response.ResourceConfig.ElasticConcurrencyEnabled)
		if response.ResourceConfig.BuildMachineType != "" {
			buildMachineType = types.StringValue(response.ResourceConfig.BuildMachineType)
		}
	}

	return Project{
		ManagePassport:                    projectManageSetting(plan.ManagePassport),
		ManageDeploymentProtection:        projectManageSetting(plan.ManageDeploymentProtection),
		ManageTrustedSources:              projectManageSetting(plan.ManageTrustedSources),
		BuildCommand:                      uncoerceString(fields.BuildCommand, types.StringPointerValue(response.BuildCommand)),
		DevCommand:                        uncoerceString(fields.DevCommand, types.StringPointerValue(response.DevCommand)),
		Environment:                       environmentEntry,
		Framework:                         types.StringPointerValue(response.Framework),
		GitRepository:                     gitRepoObj,
		ID:                                types.StringValue(response.ID),
		IgnoreCommand:                     types.StringPointerValue(response.CommandForIgnoringBuildStep),
		InstallCommand:                    uncoerceString(fields.InstallCommand, types.StringPointerValue(response.InstallCommand)),
		Name:                              types.StringValue(response.Name),
		OutputDirectory:                   uncoerceString(fields.OutputDirectory, types.StringPointerValue(response.OutputDirectory)),
		PreviewDeploymentSuffix:           types.StringPointerValue(response.PreviewDeploymentSuffix),
		PublicSource:                      fields.PublicSource, // Deprecated: no longer sent to or returned by the API; echo prior value to avoid a perpetual diff.
		RootDirectory:                     types.StringPointerValue(response.RootDirectory),
		ServerlessFunctionRegion:          serverlessFunctionRegion,
		TeamID:                            toTeamID(response.TeamID),
		Passport:                          passportState(response.Passport),
		PasswordProtection:                passwordObj,
		VercelAuthentication:              va,
		TrustedIps:                        trustedIpsObj,
		TrustedSources:                    trustedSourcesObj,
		OIDCTokenConfig:                   oidcObj,
		OptionsAllowlist:                  oalObj,
		AutoExposeSystemEnvVars:           types.BoolPointerValue(response.AutoExposeSystemEnvVars),
		PreviewComments:                   types.BoolPointerValue(response.EnablePreviewFeedback),
		EnablePreviewFeedback:             types.BoolPointerValue(response.EnablePreviewFeedback),
		EnableProductionFeedback:          types.BoolPointerValue(response.EnableProductionFeedback),
		EnableAffectedProjectsDeployments: uncoerceBool(fields.EnableAffectedProjectsDeployments, types.BoolPointerValue(response.EnableAffectedProjectsDeployments)),
		PreviewDeploymentsDisabled:        types.BoolValue(response.PreviewDeploymentsDisabled),
		AutoAssignCustomDomains:           types.BoolValue(response.AutoAssignCustomDomains),
		GitLFS:                            types.BoolValue(response.GitLFS),
		FunctionFailover:                  types.BoolPointerValue(functionFailover),
		CustomerSuccessCodeVisibility:     types.BoolValue(response.CustomerSupportCodeVisibility),
		ProtectedSourcemaps:               types.BoolValue(response.ProtectedSourcemaps),
		GitForkProtection:                 types.BoolValue(response.GitForkProtection),
		PrioritiseProductionBuilds:        types.BoolValue(response.ProductionDeploymentsFastLane),
		DirectoryListing:                  types.BoolValue(response.DirectoryListing),
		SkewProtection:                    fromSkewProtectionMaxAge(response.SkewProtectionMaxAge),
		GitComments:                       gitComments,
		GitProviderOptions:                gitProviderOptions,
		ResourceConfig:                    resourceConfig,
		NodeVersion:                       types.StringValue(response.NodeVersion),
		OnDemandConcurrentBuilds:          onDemandConcurrentBuilds,
		BuildMachineType:                  buildMachineType,
	}, nil
}

func trustedSourcesObjectFromResponse(response client.TrustedSources) types.Object {
	projects := types.SetNull(trustedSourcesProjectAttrType)
	if response.Projects != nil {
		projectValues := make([]attr.Value, 0, len(response.Projects))
		for projectID, project := range response.Projects {
			customAllow := types.SetNull(trustedSourcesAccessRuleAttrType)
			if project.CustomAllow != nil {
				ruleValues := make([]attr.Value, 0, len(project.CustomAllow))
				for _, rule := range project.CustomAllow {
					ruleValues = append(ruleValues, types.ObjectValueMust(trustedSourcesAccessRuleAttrType.AttrTypes, map[string]attr.Value{
						"from": trustedSourcesEnvMatcherObjectFromResponse(rule.From),
						"to":   trustedSourcesEnvMatcherObjectFromResponse(rule.To),
					}))
				}
				customAllow = types.SetValueMust(trustedSourcesAccessRuleAttrType, ruleValues)
			}
			projectValues = append(projectValues, types.ObjectValueMust(trustedSourcesProjectAttrType.AttrTypes, map[string]attr.Value{
				"project_id":   types.StringValue(projectID),
				"label":        types.StringPointerValue(project.Label),
				"custom_allow": customAllow,
			}))
		}
		projects = types.SetValueMust(trustedSourcesProjectAttrType, projectValues)
	}

	externalSources := types.SetNull(trustedSourcesExternalSourceAttrType)
	if response.OIDCProviders != nil {
		externalSourceValues := []attr.Value{}
		for issuer, externalSourcesForIssuer := range response.OIDCProviders {
			for _, externalSource := range externalSourcesForIssuer {
				externalSourceValues = append(externalSourceValues, types.ObjectValueMust(trustedSourcesExternalSourceAttrType.AttrTypes, map[string]attr.Value{
					"issuer": types.StringValue(issuer),
					"label":  types.StringPointerValue(externalSource.Label),
					"to":     trustedSourcesEnvMatcherObjectFromResponse(externalSource.To),
					"claims": trustedSourcesClaimsMapFromResponse(externalSource.Claims),
				}))
			}
		}
		externalSources = types.SetValueMust(trustedSourcesExternalSourceAttrType, externalSourceValues)
	}

	return types.ObjectValueMust(trustedSourcesAttrType.AttrTypes, map[string]attr.Value{
		"projects":         projects,
		"external_sources": externalSources,
	})
}

func trustedSourcesEnvMatcherObjectFromResponse(matcher client.TrustedSourcesEnvMatcher) types.Object {
	slugs := types.SetNull(types.StringType)
	if matcher.Slugs != nil {
		values := make([]attr.Value, 0, len(matcher.Slugs))
		for _, slug := range matcher.Slugs {
			values = append(values, types.StringValue(slug))
		}
		slugs = types.SetValueMust(types.StringType, values)
	}

	return types.ObjectValueMust(trustedSourcesEnvMatcherAttrType.AttrTypes, map[string]attr.Value{
		"slugs":  slugs,
		"preset": types.StringPointerValue(matcher.Preset),
	})
}

func trustedSourcesClaimsMapFromResponse(claims client.TrustedSourcesClaims) types.Map {
	if claims == nil {
		return types.MapNull(trustedSourcesClaimValuesType)
	}

	values := make(map[string]attr.Value, len(claims))
	for name, claimValues := range claims {
		setValues := make([]attr.Value, 0, len(claimValues))
		for _, value := range claimValues {
			setValues = append(setValues, types.StringValue(value))
		}
		values[name] = types.SetValueMust(types.StringType, setValues)
	}
	return types.MapValueMust(trustedSourcesClaimValuesType, values)
}

func projectResourceConfigFromResponse(response client.ProjectResponse) types.Object {
	regions := responseFunctionDefaultRegions(response)
	if response.ResourceConfig == nil && len(regions) == 0 {
		return types.ObjectNull(resourceConfigAttrType.AttrTypes)
	}

	regionValues := make([]attr.Value, 0, len(regions))
	for _, region := range regions {
		regionValues = append(regionValues, types.StringValue(region))
	}

	functionDefaultCPUType := types.StringNull()
	functionDefaultTimeout := types.Int64Null()
	fluid := types.BoolNull()
	if response.ResourceConfig != nil {
		functionDefaultCPUType = types.StringPointerValue(response.ResourceConfig.FunctionDefaultMemoryType)
		functionDefaultTimeout = types.Int64PointerValue(response.ResourceConfig.FunctionDefaultTimeout)
		fluid = types.BoolValue(response.ResourceConfig.Fluid)
	}

	return types.ObjectValueMust(resourceConfigAttrType.AttrTypes, map[string]attr.Value{
		"function_default_cpu_type": functionDefaultCPUType,
		"function_default_timeout":  functionDefaultTimeout,
		"function_default_regions":  types.SetValueMust(types.StringType, regionValues),
		"fluid":                     fluid,
	})
}

func responseFunctionDefaultRegions(response client.ProjectResponse) []string {
	if response.ResourceConfig != nil && len(response.ResourceConfig.FunctionDefaultRegions) > 0 {
		return response.ResourceConfig.FunctionDefaultRegions
	}
	if response.ServerlessFunctionRegion != nil && *response.ServerlessFunctionRegion != "" {
		return []string{*response.ServerlessFunctionRegion}
	}
	return nil
}

// Create will create a project within Vercel by calling the Vercel API.
// This is called automatically by the provider when a new resource should be created.
func (r *projectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan Project
	diags := req.Plan.Get(ctx, &plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	environment, err := plan.environment(ctx)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error parsing project environment variables",
			"Could not read environment variables, unexpected error: "+err.Error(),
		)
		return
	}

	request, diags := plan.toCreateProjectRequest(ctx, environment)
	if diags.HasError() {
		resp.Diagnostics.Append(diags...)
		return
	}
	out, err := r.client.CreateProject(ctx, plan.TeamID.ValueString(), request)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating project",
			"Could not create project, unexpected error: "+err.Error(),
		)
		return
	}

	environmentVariables, err := r.listInlineEnvironment(ctx, plan, out.ID, out.TeamID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading project environment variables",
			"Could not create project, unexpected error: "+err.Error(),
		)
		return
	}

	result, err := convertResponseToProject(ctx, out, plan, environmentVariables)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error converting project response to model",
			"Could not create project, unexpected error: "+err.Error(),
		)
		return
	}
	tflog.Info(ctx, "created project", map[string]any{
		"team_id":    result.TeamID.ValueString(),
		"project_id": result.ID.ValueString(),
		"project":    result,
	})
	diags = resp.State.Set(ctx, result)
	resp.Diagnostics.Append(setProjectIdentity(ctx, resp.Identity, result)...)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Deploy hooks
	planGit, dgr := plan.gitRepository(ctx)
	resp.Diagnostics.Append(dgr...)
	if resp.Diagnostics.HasError() {
		return
	}
	if planGit != nil && !planGit.DeployHooks.IsNull() && !planGit.DeployHooks.IsUnknown() {
		var hooks []DeployHook
		diags := planGit.DeployHooks.ElementsAs(ctx, &hooks, false)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		for _, hook := range hooks {
			hook, err := r.client.CreateDeployHook(ctx, client.CreateDeployHookRequest{
				ProjectID: result.ID.ValueString(),
				TeamID:    result.TeamID.ValueString(),
				Name:      hook.Name.ValueString(),
				Ref:       hook.Ref.ValueString(),
			})
			if err != nil {
				resp.Diagnostics.AddError(
					"Error creating deploy hook",
					"Could not create project, unexpected error: "+err.Error(),
				)
				return
			}
			out.Link.DeployHooks = append(out.Link.DeployHooks, hook)
		}
		result, err := convertResponseToProject(ctx, out, plan, environmentVariables)
		if err != nil {
			resp.Diagnostics.AddError(
				"Error converting project response to model",
				"Could not create project, unexpected error: "+err.Error(),
			)
			return
		}
		diags = resp.State.Set(ctx, result)
		resp.Diagnostics.Append(setProjectIdentity(ctx, resp.Identity, result)...)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	// Fields that have to be updated after the project is initially created.
	if plan.RequiresUpdateAfterCreation() {
		// Keep the authentication inherited during creation when applying the remaining settings.
		updatePlan := plan
		if plan.VercelAuthentication.IsNull() || plan.VercelAuthentication.IsUnknown() {
			updatePlan.VercelAuthentication = result.VercelAuthentication
		}
		req, diags := updatePlan.toUpdateProjectRequestAfterCreation(ctx, plan.Name.ValueString())
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}

		out, err = r.client.UpdateProject(ctx, result.ID.ValueString(), plan.TeamID.ValueString(), req)
		if err != nil {
			resp.Diagnostics.AddError(
				"Error updating project as part of creating project",
				"Could not update project, unexpected error: "+err.Error(),
			)
			return
		}

		result, err = convertResponseToProject(ctx, out, plan, environmentVariables)
		if err != nil {
			resp.Diagnostics.AddError(
				"Error converting project response to model",
				"Could not create project, unexpected error: "+err.Error(),
			)
			return
		}
		tflog.Info(ctx, "updated newly created project", map[string]any{
			"team_id":    result.TeamID.ValueString(),
			"project_id": result.ID.ValueString(),
		})
		diags = resp.State.Set(ctx, result)
		resp.Diagnostics.Append(setProjectIdentity(ctx, resp.Identity, result)...)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	// Production branch
	planGit, dgb := plan.gitRepository(ctx)
	resp.Diagnostics.Append(dgb...)
	if resp.Diagnostics.HasError() {
		return
	}
	if planGit == nil || planGit.ProductionBranch.IsNull() || planGit.ProductionBranch.IsUnknown() {
		return
	}

	out, err = r.client.UpdateProductionBranch(ctx, client.UpdateProductionBranchRequest{
		ProjectID: out.ID,
		Branch:    planGit.ProductionBranch.ValueString(),
		TeamID:    plan.TeamID.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating project",
			"Failed to create project, an error occurred setting the production branch: "+err.Error(),
		)
		return
	}

	result, err = convertResponseToProject(ctx, out, plan, environmentVariables)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error converting project response to model",
			"Could not create project, unexpected error: "+err.Error(),
		)
		return
	}
	tflog.Info(ctx, "updated project production branch", map[string]any{
		"team_id":    result.TeamID.ValueString(),
		"project_id": result.ID.ValueString(),
	})

	diags = resp.State.Set(ctx, result)
	resp.Diagnostics.Append(setProjectIdentity(ctx, resp.Identity, result)...)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
}

// Read will read a project from the vercel API and provide terraform with information about it.
// It is called by the provider whenever values should be read to update state.
func (r *projectResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state Project
	diags := req.State.Get(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	out, err := r.client.GetProject(ctx, state.ID.ValueString(), state.TeamID.ValueString())
	if client.NotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading project",
			fmt.Sprintf("Could not read project %s %s, unexpected error: %s",
				state.TeamID.ValueString(),
				state.ID.ValueString(),
				err,
			),
		)
		return
	}

	environmentVariables, err := r.listInlineEnvironment(ctx, state, out.ID, out.TeamID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading project environment variables",
			"Could not read project, unexpected error: "+err.Error(),
		)
		return
	}
	result, err := convertManagedProjectResponse(ctx, out, state, environmentVariables)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error converting project response to model",
			"Could not create project, unexpected error: "+err.Error(),
		)
		return
	}
	tflog.Info(ctx, "read project", map[string]any{
		"team_id":    result.TeamID.ValueString(),
		"project_id": result.ID.ValueString(),
	})

	diags = resp.State.Set(ctx, result)
	resp.Diagnostics.Append(setProjectIdentity(ctx, resp.Identity, result)...)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
}

// containsEnvVar is a helper function for working out whether a specific environment variable
// is present within a slice. It ensures that all properties of the environment variable match.
func containsEnvVar(env []EnvironmentItem, v EnvironmentItem) bool {
	for _, e := range env {
		if e.ID == v.ID {
			// we can rely on this because we use a known ID from state.
			// and new env vars have no ID
			return true
		}
	}
	return false
}

// diffEnvVars is used to determine the set of environment variables that need to be updated,
// and the set of environment variables that need to be removed.
func diffEnvVars(oldVars, newVars []EnvironmentItem) (toCreate, toRemove []EnvironmentItem) {
	toRemove = []EnvironmentItem{}
	toCreate = []EnvironmentItem{}
	for _, e := range oldVars {
		if !containsEnvVar(newVars, e) {
			toRemove = append(toRemove, e)
		}
	}
	for _, e := range newVars {
		if !containsEnvVar(oldVars, e) {
			toCreate = append(toCreate, e)
		}
	}
	return toCreate, toRemove
}

func containsDeployHook(hooks []DeployHook, h DeployHook) bool {
	for _, hook := range hooks {
		if hook.ID == h.ID {
			return true
		}
	}
	return false
}

func diffDeployHooks(ctx context.Context, new, old *GitRepository) (toCreate, toRemove []DeployHook, diags diag.Diagnostics) {
	if new == nil && old == nil {
		return nil, nil, nil
	}
	if new == nil {
		diags = old.DeployHooks.ElementsAs(ctx, &toRemove, false)
		return nil, toRemove, diags
	}
	if old == nil {
		diags = new.DeployHooks.ElementsAs(ctx, &toCreate, false)
		return toCreate, nil, diags
	}
	var oldHooks []DeployHook
	var newHooks []DeployHook
	diags = old.DeployHooks.ElementsAs(ctx, &oldHooks, false)
	if diags.HasError() {
		return nil, nil, diags
	}
	diags = new.DeployHooks.ElementsAs(ctx, &newHooks, false)
	if diags.HasError() {
		return nil, nil, diags
	}

	for _, h := range oldHooks {
		if !containsDeployHook(newHooks, h) {
			toRemove = append(toRemove, h)
		}
	}
	for _, h := range newHooks {
		if !containsDeployHook(oldHooks, h) {
			toCreate = append(toCreate, h)
		}
	}
	return toCreate, toRemove, diags
}

// Update will update a project and it's associated environment variables via the vercel API.
// Environment variables are manually diffed and updated individually. Once the environment
// variables are all updated, the project is updated too.
func (r *projectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan Project
	diags := req.Plan.Get(ctx, &plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state Project
	diags = req.State.Get(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	/* Update the environment variables first */
	planEnvs, err := plan.environment(ctx)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error parsing project environment variables",
			"Could not read environment variables, unexpected error: "+err.Error(),
		)
		return
	}
	stateEnvs, err := state.environment(ctx)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error parsing project environment variables from state",
			"Could not read environment variables, unexpected error: "+err.Error(),
		)
		return
	}

	tflog.Info(ctx, "planEnvs", map[string]any{
		"plan_envs":  planEnvs,
		"state_envs": stateEnvs,
	})

	toCreate, toRemove := diffEnvVars(stateEnvs, planEnvs)
	for _, v := range toRemove {
		err := r.client.DeleteEnvironmentVariable(ctx, state.ID.ValueString(), state.TeamID.ValueString(), v.ID.ValueString())
		if err != nil {
			resp.Diagnostics.AddError(
				"Error updating project",
				fmt.Sprintf(
					"Could not remove environment variable %s (%s), unexpected error: %s",
					v.Key.ValueString(),
					v.ID.ValueString(),
					err,
				),
			)
			return
		}
		tflog.Info(ctx, "deleted environment variable", map[string]any{
			"team_id":        plan.TeamID.ValueString(),
			"project_id":     plan.ID.ValueString(),
			"environment_id": v.ID.ValueString(),
		})
	}

	var items []client.EnvironmentVariableRequest
	for _, v := range toCreate {
		vv, diags := v.toEnvironmentVariableRequest(ctx)
		if diags.HasError() {
			resp.Diagnostics.Append(diags...)
			return
		}
		items = append(items, vv)
	}

	if items != nil {
		_, err = r.client.CreateEnvironmentVariables(
			ctx,
			client.CreateEnvironmentVariablesRequest{
				ProjectID:            plan.ID.ValueString(),
				TeamID:               plan.TeamID.ValueString(),
				EnvironmentVariables: items,
			},
		)
		if err != nil {
			resp.Diagnostics.AddError(
				"Error updating project",
				fmt.Sprintf(
					"Could not upsert environment variables for project %s, unexpected error: %s",
					plan.ID.ValueString(),
					err,
				),
			)
			return
		}
		tflog.Info(ctx, "upserted environment variables", map[string]any{
			"team_id":    plan.TeamID.ValueString(),
			"project_id": plan.ID.ValueString(),
		})
	}

	updateRequest, settings, diags := plan.changedProjectSettings(ctx, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Enabling Fluid clears a stored false failover override. Send false
	// along with the transition when the user explicitly configured it.
	if rc := updateRequest.ResourceConfig; rc != nil && rc.Fluid != nil && *rc.Fluid &&
		plan.FunctionFailover.Equal(types.BoolValue(false)) && !req.Config.Raw.IsNull() {
		var configured types.Bool
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("function_failover"), &configured)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if !configured.IsNull() {
			updateRequest.ServerlessFunctionZeroConfigFailover = plan.FunctionFailover.ValueBoolPointer()
		}
	}

	var out client.ProjectResponse
	if updateRequest != (client.UpdateProjectRequest{}) {
		out, err = r.client.UpdateProject(ctx, state.ID.ValueString(), state.TeamID.ValueString(), updateRequest)
	} else {
		out, err = r.client.GetProject(ctx, state.ID.ValueString(), state.TeamID.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError(
			"Error updating project",
			fmt.Sprintf(
				"Could not update project %s %s, unexpected error: %s",
				state.TeamID.ValueString(),
				state.ID.ValueString(),
				err,
			),
		)
		return
	}

	planGit, dpg := plan.gitRepository(ctx)
	resp.Diagnostics.Append(dpg...)
	stateGit, dsg := state.gitRepository(ctx)
	resp.Diagnostics.Append(dsg...)
	if resp.Diagnostics.HasError() {
		return
	}

	wasUnlinked := false
	if (planGit != nil && planGit.isDifferentRepo(stateGit)) || (planGit == nil && stateGit != nil) {
		if stateGit != nil {
			out, err = r.client.UnlinkGitRepoFromProject(ctx, plan.ID.ValueString(), plan.TeamID.ValueString())
			wasUnlinked = true
			if err != nil {
				resp.Diagnostics.AddError(
					"Error updating project",
					fmt.Sprintf(
						"Could not update project unlinking git repo %s %s, unexpected error: %s",
						state.TeamID.ValueString(),
						state.ID.ValueString(),
						err,
					),
				)
				return
			}
		}

		if planGit != nil {
			out, err = r.client.LinkGitRepoToProject(ctx, client.LinkGitRepoToProjectRequest{
				ProjectID: plan.ID.ValueString(),
				TeamID:    plan.TeamID.ValueString(),
				Repo:      planGit.Repo.ValueString(),
				Type:      planGit.Type.ValueString(),
			})
			if err != nil {
				resp.Diagnostics.AddError(
					"Error updating project",
					fmt.Sprintf(
						"Could not update project git repo %s %s, unexpected error: %s",
						state.TeamID.ValueString(),
						state.ID.ValueString(),
						err,
					),
				)
				return
			}
		}
	}

	if planGit != nil && !planGit.ProductionBranch.IsUnknown() &&
		!planGit.ProductionBranch.IsNull() && // we know the value the production branch _should_ be
		(wasUnlinked || // and we either unlinked the repo,
			(stateGit == nil || // or the production branch was never set
				// or the production branch was/is something else
				stateGit.ProductionBranch.ValueString() != planGit.ProductionBranch.ValueString())) {

		out, err = r.client.UpdateProductionBranch(ctx, client.UpdateProductionBranchRequest{
			ProjectID: plan.ID.ValueString(),
			TeamID:    plan.TeamID.ValueString(),
			Branch:    planGit.ProductionBranch.ValueString(),
		})
		if err != nil {
			resp.Diagnostics.AddError(
				"Error updating project",
				fmt.Sprintf(
					"Could not update project production branch %s %s to '%s', unexpected error: %s",
					state.TeamID.ValueString(),
					state.ID.ValueString(),
					planGit.ProductionBranch.ValueString(),
					err,
				),
			)
			return
		}
	}

	hooksToCreate, hooksToRemove, diags := diffDeployHooks(ctx, planGit, stateGit)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, h := range hooksToRemove {
		err := r.client.DeleteDeployHook(ctx, client.DeleteDeployHookRequest{
			ProjectID: plan.ID.ValueString(),
			TeamID:    plan.TeamID.ValueString(),
			ID:        h.ID.ValueString(),
		})
		if err != nil {
			resp.Diagnostics.AddError(
				"Error deleting deploy hook",
				"Could not update project, unexpected error: "+err.Error(),
			)
			return
		}
	}
	for _, h := range hooksToCreate {
		_, err := r.client.CreateDeployHook(ctx, client.CreateDeployHookRequest{
			ProjectID: plan.ID.ValueString(),
			TeamID:    plan.TeamID.ValueString(),
			Name:      h.Name.ValueString(),
			Ref:       h.Ref.ValueString(),
		})
		if err != nil {
			resp.Diagnostics.AddError(
				"Error creating deploy hook",
				"Could not update project, unexpected error: "+err.Error(),
			)
			return
		}
	}
	if hooksToCreate != nil || hooksToRemove != nil {
		// Re-fetch the project to ensure the hooks afterwards are all correct
		out, err = r.client.GetProject(ctx, plan.ID.ValueString(), plan.TeamID.ValueString())
		if err != nil {
			resp.Diagnostics.AddError(
				"Error reading project",
				"Could not update project, unexpected error: "+err.Error(),
			)
			return
		}
	}

	environmentVariables, err := r.listInlineEnvironment(ctx, plan, out.ID, out.TeamID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading project environment variables",
			"Could not update project, unexpected error: "+err.Error(),
		)
		return
	}
	result, err := convertManagedProjectResponse(ctx, out, plan, environmentVariables)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error converting project response to model",
			"Could not update project, unexpected error: "+err.Error(),
		)
		return
	}
	tflog.Info(ctx, "updated project", map[string]any{
		"team_id":    result.TeamID.ValueString(),
		"project_id": result.ID.ValueString(),
	})

	diags = resp.State.Set(ctx, result)
	if !diags.HasError() {
		diags.Append(settings.retainPlannedValues(ctx, req.Plan, &resp.State)...)
	}
	resp.Diagnostics.Append(setProjectIdentity(ctx, resp.Identity, result)...)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
}

// Delete a project and any associated environment variables from within terraform.
// Environment variables do not need to be explicitly deleted, as Vercel will automatically prune them.
func (r *projectResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state Project
	diags := req.State.Get(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.DeleteProject(ctx, state.ID.ValueString(), state.TeamID.ValueString())
	if client.NotFound(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError(
			"Error deleting project",
			fmt.Sprintf(
				"Could not delete project %s %s, unexpected error: %s",
				state.TeamID.ValueString(),
				state.ID.ValueString(),
				err,
			),
		)
		return
	}

	tflog.Info(ctx, "deleted project", map[string]any{
		"team_id":    state.TeamID.ValueString(),
		"project_id": state.ID.ValueString(),
	})
}

// ImportState takes an identifier and reads all the project information from the Vercel API.
// Note that environment variables are also read. The results are then stored in terraform state.
func (r *projectResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	var teamID, projectID string
	if req.Identity != nil && !req.Identity.Raw.IsNull() {
		var identity projectIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identity)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if identity.ProjectID.IsNull() || identity.ProjectID.IsUnknown() || identity.ProjectID.ValueString() == "" || identity.TeamID.IsUnknown() {
			resp.Diagnostics.AddError("Error importing project", "project_id must be a known, non-empty project ID and team_id must be known when provided.")
			return
		}
		projectID, teamID = identity.ProjectID.ValueString(), identity.TeamID.ValueString()
	} else {
		var ok bool
		teamID, projectID, ok = splitInto1Or2(req.ID)
		if !ok {
			resp.Diagnostics.AddError("Error importing project", fmt.Sprintf("Invalid id '%s' specified. should be in format \"team_id/project_id\" or \"project_id\"", req.ID))
			return
		}
	}

	out, err := r.client.GetProject(ctx, projectID, teamID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading project",
			fmt.Sprintf("Could not get project %s %s, unexpected error: %s",
				teamID,
				projectID,
				err,
			),
		)
		return
	}

	environmentVariables, err := r.listInlineEnvironment(ctx, nullProject, out.ID, out.TeamID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading project environment variables",
			"Could not import project, unexpected error: "+err.Error(),
		)
		return
	}
	result, err := convertResponseToProject(ctx, out, nullProject, environmentVariables)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error converting project response to model",
			"Could not import project, unexpected error: "+err.Error(),
		)
		return
	}
	tflog.Info(ctx, "imported project", map[string]any{
		"team_id":    result.TeamID.ValueString(),
		"project_id": result.ID.ValueString(),
	})

	diags := resp.State.Set(ctx, result)
	resp.Diagnostics.Append(setProjectIdentity(ctx, resp.Identity, result)...)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
}

func projectManageSetting(value types.Bool) types.Bool {
	if value.IsNull() || value.IsUnknown() {
		return types.BoolValue(true)
	}
	return value
}
