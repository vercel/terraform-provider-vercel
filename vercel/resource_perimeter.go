package vercel

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

var (
	_ resource.Resource                   = &perimeterResource{}
	_ resource.ResourceWithConfigure      = &perimeterResource{}
	_ resource.ResourceWithImportState    = &perimeterResource{}
	_ resource.ResourceWithValidateConfig = &perimeterResource{}
)

func newPerimeterResource() resource.Resource {
	return &perimeterResource{}
}

type perimeterResource struct {
	client *client.Client
}

type perimeterResourceModel struct {
	ID                  types.String `tfsdk:"id"`
	TeamID              types.String `tfsdk:"team_id"`
	Name                types.String `tfsdk:"name"`
	Version             types.Int64  `tfsdk:"version"`
	ChangeMessage       types.String `tfsdk:"change_message"`
	Policy              types.Object `tfsdk:"policy"`
	AuthorizedWorkloads types.Set    `tfsdk:"authorized_workload"`
	DefaultRoute        types.Object `tfsdk:"default_route"`
	Routes              types.Set    `tfsdk:"route"`
}

func emptyPerimeterResourceModel() perimeterResourceModel {
	return perimeterResourceModel{
		ID:                  types.StringNull(),
		TeamID:              types.StringNull(),
		Name:                types.StringNull(),
		Version:             types.Int64Null(),
		ChangeMessage:       types.StringNull(),
		Policy:              types.ObjectNull(perimeterPolicyAttrTypes),
		AuthorizedWorkloads: types.SetNull(perimeterWorkloadObjectType),
		DefaultRoute:        types.ObjectNull(perimeterDefaultRouteAttrTypes),
		Routes:              types.SetNull(perimeterRouteObjectType),
	}
}

func (m perimeterResourceModel) config(ctx context.Context) (perimeterConfig, diag.Diagnostics) {
	return perimeterConfigFromModel(ctx, m.Policy, m.AuthorizedWorkloads, m.DefaultRoute, m.Routes)
}

// toPerimeterResourceModel converts an API Perimeter to state, keeping the
// shape of prior for empty values.
func toPerimeterResourceModel(ctx context.Context, p client.Perimeter, prior perimeterResourceModel) (perimeterResourceModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	cfg := perimeterConfigFromAPI(p)
	out := perimeterResourceModel{
		ID:            types.StringValue(p.Metadata.ID),
		TeamID:        toTeamID(p.Metadata.OwnerID),
		Name:          types.StringValue(p.Metadata.Name),
		Version:       types.Int64Value(p.Metadata.Version),
		ChangeMessage: prior.ChangeMessage,
	}
	var d diag.Diagnostics
	out.Policy, d = perimeterPolicyValue(ctx, cfg, prior.Policy, false)
	diags.Append(d...)
	out.AuthorizedWorkloads, d = perimeterWorkloadsValue(ctx, cfg, prior.AuthorizedWorkloads, false)
	diags.Append(d...)
	out.DefaultRoute, d = perimeterDefaultRouteValue(ctx, cfg, prior.DefaultRoute, false)
	diags.Append(d...)
	out.Routes, d = perimeterRoutesValue(ctx, cfg, prior.Routes, false)
	diags.Append(d...)
	return out, diags
}

func (r *perimeterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_perimeter"
}

func (r *perimeterResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	r.client = c
}

func perimeterNetworkBlock(description string) schema.SetNestedBlock {
	return schema.SetNestedBlock{
		Description: description,
		NestedObject: schema.NestedBlockObject{
			Attributes: map[string]schema.Attribute{
				"network_id": schema.StringAttribute{
					Required:    true,
					Description: "The ID of the Secure Compute network.",
					Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
				},
				"region": schema.StringAttribute{
					Required:    true,
					Description: "The Vercel region of the network, such as `iad1`.",
					Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
				},
			},
		},
	}
}

func (r *perimeterResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	stringSet := func(description string) schema.SetAttribute {
		return schema.SetAttribute{
			Optional:    true,
			ElementType: types.StringType,
			Description: description,
			Validators:  []validator.Set{setvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(1))},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: `Provides a Perimeter resource.

A Perimeter is the network policy and outbound route behind Egress Firewall. It controls which destinations the workloads of authorized projects can connect to, and where allowed traffic leaves Vercel's network.

` + perimeterBetaNotice + `

~> A Perimeter cannot be deleted while it authorizes workloads. Remove every ` + "`authorized_workload`" + ` block and apply before destroying the resource.`,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The ID of the Perimeter.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"team_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The ID of the team that owns the Perimeter. Required when configuring a team resource if a default team has not been set in the provider.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseNonNullStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "The name of the Perimeter. Unique within the team. Names use lowercase letters, numbers, and hyphens, and start and end with a letter or number.",
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 100),
					stringvalidator.RegexMatches(perimeterNameRegex, "must use lowercase letters, numbers, and hyphens, and start and end with a letter or number"),
				},
			},
			"version": schema.Int64Attribute{
				Computed:    true,
				Description: "The current version of the Perimeter. Every configuration change creates a new version.",
			},
			"change_message": schema.StringAttribute{
				Optional:    true,
				Description: "A description of the change, recorded on the versions created when the Perimeter is renamed or its configuration is updated. The API does not record a description when the Perimeter is created. It is not read back from the API.",
				Validators:  []validator.String{stringvalidator.LengthAtMost(250)},
			},
		},
		Blocks: map[string]schema.Block{
			"policy": schema.SingleNestedBlock{
				Description: "Which destinations workloads can reach. Omit the block, or leave it empty, to allow all public destinations. A policy allows either domains or CIDR ranges, not both. Denied CIDR ranges apply with either.",
				Attributes: map[string]schema.Attribute{
					"block_all": schema.BoolAttribute{
						Optional:    true,
						Description: "Block every outbound connection, including DNS. Cannot be combined with any list.",
					},
					"allowed_domains": stringSet("Domains workloads can reach over TLS, matched against the SNI. Supports a leading wildcard such as `*.example.com`. All other traffic is blocked."),
					"denied_domains":  stringSet("Domains workloads cannot reach."),
					"allowed_cidrs":   stringSet("IPv4 CIDR ranges workloads can reach. All other traffic is blocked."),
					"denied_cidrs":    stringSet("IPv4 CIDR ranges workloads cannot reach, even when an allowed domain resolves into them."),
				},
			},
			"authorized_workload": schema.SetNestedBlock{
				Description: "A project, or all projects, whose workloads of the given types can use the Perimeter. Workloads still need to be attached to the Perimeter separately.",
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"project_id": schema.StringAttribute{
							Optional:    true,
							Description: "The ID of the project. Exactly one of `project_id` or `all_projects` must be set.",
							Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
						},
						"all_projects": schema.BoolAttribute{
							Optional:    true,
							Description: "Authorize every project in the team. Must be `true` when set. Exactly one of `project_id` or `all_projects` must be set.",
						},
						"workload_types": schema.SetAttribute{
							Required:    true,
							ElementType: types.StringType,
							Description: "The workload types that can use the Perimeter. One or more of " + quotedList(perimeterWorkloadTypes) + ".",
							Validators: []validator.Set{
								setvalidator.SizeAtLeast(1),
								setvalidator.ValueStringsAre(stringvalidator.OneOf(perimeterWorkloadTypes...)),
							},
						},
						"enforced": schema.BoolAttribute{
							Optional:    true,
							Computed:    true,
							Default:     booldefault.StaticBool(false),
							Description: "Enforce the Perimeter for every project in the team: new workloads of these types that do not name a Perimeter start in this one. Requires `all_projects = true`, and the Perimeter cannot route to Secure Compute. Only one Perimeter of a team can enforce a workload type. Setting it to `false`, or removing it, stops enforcement. To enforce only some of the authorized types, use a second `all_projects` block without `enforced`.",
						},
					},
				},
			},
			"default_route": schema.SingleNestedBlock{
				Description: "Where allowed traffic leaves Vercel's network when no `route` matches. Omit the block to route directly to the internet.",
				Attributes: map[string]schema.Attribute{
					"type": schema.StringAttribute{
						Optional:    true,
						Description: "The route type. One of `direct_internet` or `secure_compute`. Required when the block is set.",
						Validators:  []validator.String{stringvalidator.OneOf(perimeterRouteDirectInternet, perimeterRouteSecureCompute)},
					},
				},
				Blocks: map[string]schema.Block{
					"secure_compute_network": perimeterNetworkBlock("A Secure Compute network to route through, at most one per region. Required when `type` is `secure_compute`."),
				},
			},
			"route": schema.SetNestedBlock{
				Description: "Routes traffic matching any of its domains or CIDR ranges differently from `default_route`. At most one `route` block is supported; it can match both domains and CIDR ranges. At most one of `default_route` or a `route` may target Secure Compute.",
				Validators:  []validator.Set{setvalidator.SizeAtMost(1)},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"domains": stringSet("Domains to match against the TLS SNI or HTTP Host. Supports a leading wildcard such as `*.example.com`."),
						"cidrs":   stringSet("IPv4 CIDR ranges to match."),
						"type": schema.StringAttribute{
							Required:    true,
							Description: "Where matching traffic goes. One of `default`, `direct_internet`, or `secure_compute`.",
							Validators:  []validator.String{stringvalidator.OneOf(perimeterRouteDefault, perimeterRouteDirectInternet, perimeterRouteSecureCompute)},
						},
					},
					Blocks: map[string]schema.Block{
						"secure_compute_network": perimeterNetworkBlock("A Secure Compute network to route through, at most one per region. Required when `type` is `secure_compute`."),
					},
				},
			},
		},
	}
}

func quotedList(values []string) string {
	quoted := make([]string, 0, len(values))
	for _, v := range values {
		quoted = append(quoted, "`"+v+"`")
	}
	return strings.Join(quoted, ", ")
}

func knownSetLen(s types.Set) (int, bool) {
	if s.IsUnknown() {
		return 0, false
	}
	return len(s.Elements()), true
}

func validatePerimeterTarget(p path.Path, routeType types.String, networks types.Set, diags *diag.Diagnostics) {
	count, ok := knownSetLen(networks)
	if routeType.IsUnknown() || !ok {
		return
	}
	switch routeType.ValueString() {
	case perimeterRouteSecureCompute:
		if count == 0 {
			diags.AddAttributeError(p.AtName("secure_compute_network"), "Missing Secure Compute network", "At least one `secure_compute_network` block is required when `type` is `secure_compute`.")
		}
	default:
		if count > 0 {
			diags.AddAttributeError(p.AtName("secure_compute_network"), "Unexpected Secure Compute network", "`secure_compute_network` blocks are only allowed when `type` is `secure_compute`.")
		}
	}
}

func (r *perimeterResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config perimeterResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	opts := basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true}

	if !config.Policy.IsNull() && !config.Policy.IsUnknown() {
		var p perimeterPolicyModel
		resp.Diagnostics.Append(config.Policy.As(ctx, &p, opts)...)
		lists := map[string]types.Set{
			"allowed_domains": p.AllowedDomains,
			"denied_domains":  p.DeniedDomains,
			"allowed_cidrs":   p.AllowedCIDRs,
			"denied_cidrs":    p.DeniedCIDRs,
		}
		if p.BlockAll.ValueBool() {
			for name, list := range lists {
				if n, ok := knownSetLen(list); ok && n > 0 {
					resp.Diagnostics.AddAttributeError(path.Root("policy").AtName(name), "Invalid policy", "`block_all` cannot be combined with `"+name+"`.")
				}
			}
		}
		allowedCIDRs, _ := knownSetLen(p.AllowedCIDRs)
		allowedDomains, _ := knownSetLen(p.AllowedDomains)
		deniedDomains, _ := knownSetLen(p.DeniedDomains)
		if allowedCIDRs > 0 && allowedDomains+deniedDomains > 0 {
			resp.Diagnostics.AddAttributeError(path.Root("policy").AtName("allowed_cidrs"), "Invalid policy", "`allowed_cidrs` cannot be combined with `allowed_domains` or `denied_domains`. A policy allows either domains or CIDR ranges.")
		}
	}

	enforced := false
	if !config.AuthorizedWorkloads.IsNull() && !config.AuthorizedWorkloads.IsUnknown() {
		var workloads []perimeterWorkloadModel
		resp.Diagnostics.Append(config.AuthorizedWorkloads.ElementsAs(ctx, &workloads, false)...)
		seen := map[string]bool{}
		allProjectsTypes := map[string]int{}
		for _, w := range workloads {
			p := path.Root("authorized_workload")
			if w.ProjectID.IsUnknown() || w.AllProjects.IsUnknown() || w.Enforced.IsUnknown() {
				continue
			}
			if w.Enforced.ValueBool() {
				enforced = true
				if !w.AllProjects.ValueBool() {
					resp.Diagnostics.AddAttributeError(p, "Invalid authorized workload", "`enforced` requires `all_projects = true`. A Perimeter is enforced for every project in the team, never for a single project.")
					continue
				}
			}
			if !w.AllProjects.IsNull() && !w.AllProjects.ValueBool() {
				resp.Diagnostics.AddAttributeError(p, "Invalid authorized workload", "`all_projects` must be `true` when set. Use `project_id` to authorize a single project.")
				continue
			}
			if w.ProjectID.IsNull() == w.AllProjects.IsNull() {
				resp.Diagnostics.AddAttributeError(p, "Invalid authorized workload", "Exactly one of `project_id` or `all_projects` must be set.")
				continue
			}
			key := "all projects"
			if !w.ProjectID.IsNull() {
				key = "project " + w.ProjectID.ValueString()
			} else {
				if w.Enforced.ValueBool() {
					key = "all projects with `enforced = true`"
				}
				if !w.WorkloadTypes.IsUnknown() {
					for _, workloadType := range setStrings(ctx, w.WorkloadTypes, &resp.Diagnostics) {
						allProjectsTypes[workloadType]++
						if allProjectsTypes[workloadType] == 2 {
							resp.Diagnostics.AddAttributeError(p, "Duplicate authorized workload", "Workload type `"+workloadType+"` is in two `all_projects` blocks. List it only in the block with `enforced = true` to enforce it, or only in the other to authorize it without enforcing.")
						}
					}
				}
			}
			if seen[key] {
				resp.Diagnostics.AddAttributeError(p, "Duplicate authorized workload", "Only one `authorized_workload` block may target "+key+". Combine their `workload_types`.")
			}
			seen[key] = true
		}
	}

	const enforcedSecureCompute = "A Perimeter that routes through Secure Compute cannot be enforced. Remove `enforced` from the `authorized_workload` blocks, or route directly to the internet."
	defaultSecureCompute := false
	if !config.DefaultRoute.IsNull() && !config.DefaultRoute.IsUnknown() {
		var d perimeterDefaultRouteModel
		resp.Diagnostics.Append(config.DefaultRoute.As(ctx, &d, opts)...)
		if d.Type.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("default_route").AtName("type"), "Missing default route type", "`type` is required when the `default_route` block is set.")
		}
		validatePerimeterTarget(path.Root("default_route"), d.Type, d.Networks, &resp.Diagnostics)
		defaultSecureCompute = d.Type.ValueString() == perimeterRouteSecureCompute
		if enforced && defaultSecureCompute {
			resp.Diagnostics.AddAttributeError(path.Root("default_route").AtName("type"), "Invalid default route", enforcedSecureCompute)
		}
	}

	if !config.Routes.IsNull() && !config.Routes.IsUnknown() {
		for _, element := range config.Routes.Elements() {
			object, ok := element.(types.Object)
			if !ok || object.IsUnknown() {
				continue
			}
			var route perimeterRouteModel
			resp.Diagnostics.Append(object.As(ctx, &route, opts)...)
			p := path.Root("route").AtSetValue(element)
			validatePerimeterTarget(p, route.Type, route.Networks, &resp.Diagnostics)
			domains, domainsKnown := knownSetLen(route.Domains)
			cidrs, cidrsKnown := knownSetLen(route.CIDRs)
			if domainsKnown && cidrsKnown && domains+cidrs == 0 {
				resp.Diagnostics.AddAttributeError(p, "Invalid route", "A `route` must match at least one domain or CIDR range.")
			}
			if defaultSecureCompute && route.Type.ValueString() == perimeterRouteSecureCompute {
				resp.Diagnostics.AddAttributeError(p.AtName("type"), "Invalid route", "`default_route` and a `route` cannot both target Secure Compute.")
			}
			if enforced && route.Type.ValueString() == perimeterRouteSecureCompute {
				resp.Diagnostics.AddAttributeError(p.AtName("type"), "Invalid route", enforcedSecureCompute)
			}
		}
	}
}

// ownerID resolves the team ID that authorized workloads are recorded under.
func (r *perimeterResource) ownerID(ctx context.Context, teamID string) (string, error) {
	tid := r.client.TeamID(teamID)
	if tid == "" {
		return "", fmt.Errorf("a team is required: set team_id on the resource or a default team on the provider")
	}
	if strings.HasPrefix(tid, "team_") {
		return tid, nil
	}
	team, err := r.client.Team(ctx, tid)
	if err != nil {
		return "", fmt.Errorf("could not resolve team %s: %w", tid, err)
	}
	return team.ID, nil
}

func perimeterAPIErrorDetail(err error) string {
	switch {
	case client.NotFound(err):
		return fmt.Sprintf("%s. The Perimeter does not exist.", err)
	case client.PerimeterConflict(err):
		return fmt.Sprintf("%s. The Perimeter changed outside of Terraform since it was last read. Run `terraform apply -refresh-only` or plan again, then retry.", err)
	case client.PerimeterEnforcementConflict(err):
		return fmt.Sprintf("%s. Only one Perimeter of a team can enforce a workload type. Stop enforcing it on the other Perimeter first, then retry.", strings.TrimSuffix(err.Error(), "."))
	}
	return err.Error()
}

func (r *perimeterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan perimeterResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg, diags := plan.config(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ownerID, err := r.ownerID(ctx, plan.TeamID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error creating Perimeter", err.Error())
		return
	}

	// The API refuses enforced on create, so enforcement is turned on by a
	// replacement right after.
	workloads := cfg.workloadsToAPI(ownerID)
	for i := range workloads {
		workloads[i].Enforced = false
	}
	out, err := r.client.CreatePerimeter(ctx, client.CreatePerimeterRequest{
		TeamID:              plan.TeamID.ValueString(),
		Metadata:            client.CreatePerimeterMetadata{Name: plan.Name.ValueString()},
		Policy:              cfg.policyToAPI(),
		AuthorizedWorkloads: workloads,
		DefaultRoute:        cfg.DefaultRoute.toAPI(),
		Routes:              cfg.routesToAPI(),
	})
	if client.NotFound(err) {
		resp.Diagnostics.AddError("Error creating Perimeter", fmt.Sprintf("Could not create Perimeter %s: %s. The team does not have access to the Egress Firewall private beta.", plan.Name.ValueString(), err))
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error creating Perimeter", "Could not create Perimeter "+plan.Name.ValueString()+": "+perimeterAPIErrorDetail(err))
		return
	}

	var enforceErr error
	if cfg.enforced() {
		var enforcedOut client.Perimeter
		enforcedOut, enforceErr = r.client.PutPerimeter(ctx, client.PutPerimeterRequest{
			TeamID:              plan.TeamID.ValueString(),
			PerimeterID:         out.Metadata.ID,
			PreviousVersion:     out.Metadata.Version,
			Policy:              cfg.policyToAPI(),
			AuthorizedWorkloads: cfg.workloadsToAPI(ownerID),
			DefaultRoute:        cfg.DefaultRoute.toAPI(),
			Routes:              cfg.routesToAPI(),
			Description:         plan.ChangeMessage.ValueString(),
		})
		if enforceErr == nil {
			out = enforcedOut
		}
	}

	result, diags := toPerimeterResourceModel(ctx, out, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if enforceErr != nil {
		// State keeps the created Perimeter with enforcement off. Terraform
		// marks it tainted because the create returned an error.
		resp.Diagnostics.AddError("Error enforcing Perimeter", fmt.Sprintf(
			"Perimeter %s (%s) was created, but enforcement could not be turned on: %s\n\nEnforcement is off and the state records it as off. "+
				"Terraform marks the resource as tainted; replacing it fails while it authorizes workloads, so run `terraform untaint` on this resource, fix the cause, and apply again to turn enforcement on in place.",
			out.Metadata.Name, out.Metadata.ID, perimeterAPIErrorDetail(enforceErr)))
		resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
		return
	}
	tflog.Info(ctx, "Created Perimeter", map[string]any{"id": result.ID.ValueString(), "team_id": result.TeamID.ValueString(), "version": out.Metadata.Version})
	resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
}

func (r *perimeterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state perimeterResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := r.client.GetPerimeter(ctx, client.GetPerimeterRequest{TeamID: state.TeamID.ValueString(), IDOrName: state.ID.ValueString()})
	if client.NotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading Perimeter", "Could not read Perimeter "+state.ID.ValueString()+": "+perimeterAPIErrorDetail(err))
		return
	}
	result, diags := toPerimeterResourceModel(ctx, out, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
}

func (r *perimeterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state perimeterResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	planCfg, diags := plan.config(ctx)
	resp.Diagnostics.Append(diags...)
	stateCfg, diags := state.config(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	teamID := state.TeamID.ValueString()
	id := state.ID.ValueString()
	version := state.Version.ValueInt64()
	description := plan.ChangeMessage.ValueString()
	var latest *client.Perimeter

	if plan.Name.ValueString() != state.Name.ValueString() {
		out, err := r.client.RenamePerimeter(ctx, client.RenamePerimeterRequest{
			TeamID:          teamID,
			PerimeterID:     id,
			PreviousVersion: version,
			Name:            plan.Name.ValueString(),
			Description:     description,
		})
		if err != nil {
			resp.Diagnostics.AddError("Error renaming Perimeter", "Could not rename Perimeter "+id+": "+perimeterAPIErrorDetail(err))
			return
		}
		latest = &out
		version = out.Metadata.Version
	}

	if !reflect.DeepEqual(planCfg, stateCfg) {
		ownerID, err := r.ownerID(ctx, teamID)
		if err != nil {
			resp.Diagnostics.AddError("Error updating Perimeter", err.Error())
			return
		}
		out, err := r.client.PutPerimeter(ctx, client.PutPerimeterRequest{
			TeamID:              teamID,
			PerimeterID:         id,
			PreviousVersion:     version,
			Policy:              planCfg.policyToAPI(),
			AuthorizedWorkloads: planCfg.workloadsToAPI(ownerID),
			DefaultRoute:        planCfg.DefaultRoute.toAPI(),
			Routes:              planCfg.routesToAPI(),
			Description:         description,
		})
		if err != nil {
			resp.Diagnostics.AddError("Error updating Perimeter", "Could not update Perimeter "+id+": "+perimeterAPIErrorDetail(err))
			return
		}
		latest = &out
	}

	if latest == nil {
		plan.Version = state.Version
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
		return
	}
	result, diags := toPerimeterResourceModel(ctx, *latest, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	tflog.Info(ctx, "Updated Perimeter", map[string]any{"id": id, "version": latest.Metadata.Version})
	resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
}

func perimeterWorkloadsStillAuthorizedDetail(cfg perimeterConfig) string {
	scopes := make([]string, 0, len(cfg.Workloads))
	for _, g := range cfg.Workloads {
		scope := "project " + g.ProjectID
		if g.AllProjects {
			scope = "all projects"
		}
		scopes = append(scopes, fmt.Sprintf("%s (%s)", scope, strings.Join(g.WorkloadTypes, ", ")))
	}
	return "The Perimeter still authorizes workloads for: " + strings.Join(scopes, "; ") +
		". Detach the Perimeter from those workloads, remove every `authorized_workload` block and apply, then destroy the Perimeter."
}

func (r *perimeterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state perimeterResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	teamID := state.TeamID.ValueString()
	id := state.ID.ValueString()

	out, err := r.client.GetPerimeter(ctx, client.GetPerimeterRequest{TeamID: teamID, IDOrName: id})
	if client.NotFound(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error deleting Perimeter", "Could not read Perimeter "+id+": "+perimeterAPIErrorDetail(err))
		return
	}
	if len(out.AuthorizedWorkloads) > 0 {
		resp.Diagnostics.AddError("Perimeter still authorizes workloads", perimeterWorkloadsStillAuthorizedDetail(perimeterConfigFromAPI(out)))
		return
	}

	err = r.client.DeletePerimeter(ctx, client.DeletePerimeterRequest{TeamID: teamID, PerimeterID: id, PreviousVersion: out.Metadata.Version})
	if client.NotFound(err) {
		return
	}
	if client.PerimeterWorkloadsStillAuthorized(err) {
		resp.Diagnostics.AddError("Perimeter still authorizes workloads", "Workloads were authorized while the Perimeter was being deleted. Remove them, then destroy the Perimeter again.")
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error deleting Perimeter", "Could not delete Perimeter "+id+": "+perimeterAPIErrorDetail(err))
		return
	}
	tflog.Info(ctx, "Deleted Perimeter", map[string]any{"id": id, "team_id": teamID})
}

func (r *perimeterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	teamID, idOrName, ok := splitInto1Or2(req.ID)
	if !ok || idOrName == "" {
		resp.Diagnostics.AddError(
			"Invalid ID specified",
			fmt.Sprintf("Invalid ID '%s' specified. It should match the following format \"perimeter_id_or_name\" or \"team_id/perimeter_id_or_name\"", req.ID),
		)
		return
	}
	out, err := r.client.GetPerimeter(ctx, client.GetPerimeterRequest{TeamID: teamID, IDOrName: idOrName})
	if err != nil {
		resp.Diagnostics.AddError("Error importing Perimeter", "Could not read Perimeter "+idOrName+": "+perimeterAPIErrorDetail(err))
		return
	}
	result, diags := toPerimeterResourceModel(ctx, out, emptyPerimeterResourceModel())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
}
