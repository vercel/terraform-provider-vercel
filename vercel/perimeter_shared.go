package vercel

import (
	"context"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

const (
	perimeterRouteDefault        = "default"
	perimeterRouteDirectInternet = "direct_internet"
	perimeterRouteSecureCompute  = "secure_compute"

	perimeterBetaNotice = "**Private beta:** Egress Firewall is in private beta and may change in backwards-incompatible ways. See the [Egress Firewall documentation](https://vercel.com/docs/vercel-firewall/egress-firewall) to request access."
)

var (
	perimeterWorkloadTypes = []string{"build", "ci", "daemon", "function", "sandbox", "vcr"}
	perimeterIDRegex       = regexp.MustCompile(`^pmtr_[a-z0-9]{28}$`)
	perimeterNameRegex     = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,98}[a-z0-9])?$`)
)

type perimeterPolicyModel struct {
	BlockAll       types.Bool `tfsdk:"block_all"`
	AllowedDomains types.Set  `tfsdk:"allowed_domains"`
	DeniedDomains  types.Set  `tfsdk:"denied_domains"`
	AllowedCIDRs   types.Set  `tfsdk:"allowed_cidrs"`
	DeniedCIDRs    types.Set  `tfsdk:"denied_cidrs"`
}

type perimeterWorkloadModel struct {
	ProjectID     types.String `tfsdk:"project_id"`
	AllProjects   types.Bool   `tfsdk:"all_projects"`
	WorkloadTypes types.Set    `tfsdk:"workload_types"`
	Enforced      types.Bool   `tfsdk:"enforced"`
}

type perimeterNetworkModel struct {
	NetworkID types.String `tfsdk:"network_id"`
	Region    types.String `tfsdk:"region"`
}

type perimeterDefaultRouteModel struct {
	Type     types.String `tfsdk:"type"`
	Networks types.Set    `tfsdk:"secure_compute_network"`
}

type perimeterRouteModel struct {
	Domains  types.Set    `tfsdk:"domains"`
	CIDRs    types.Set    `tfsdk:"cidrs"`
	Type     types.String `tfsdk:"type"`
	Networks types.Set    `tfsdk:"secure_compute_network"`
}

var (
	perimeterPolicyAttrTypes = map[string]attr.Type{
		"block_all":       types.BoolType,
		"allowed_domains": types.SetType{ElemType: types.StringType},
		"denied_domains":  types.SetType{ElemType: types.StringType},
		"allowed_cidrs":   types.SetType{ElemType: types.StringType},
		"denied_cidrs":    types.SetType{ElemType: types.StringType},
	}
	perimeterWorkloadAttrTypes = map[string]attr.Type{
		"project_id":     types.StringType,
		"all_projects":   types.BoolType,
		"workload_types": types.SetType{ElemType: types.StringType},
		"enforced":       types.BoolType,
	}
	perimeterNetworkAttrTypes = map[string]attr.Type{
		"network_id": types.StringType,
		"region":     types.StringType,
	}
	perimeterNetworkSetType        = types.SetType{ElemType: types.ObjectType{AttrTypes: perimeterNetworkAttrTypes}}
	perimeterDefaultRouteAttrTypes = map[string]attr.Type{
		"type":                   types.StringType,
		"secure_compute_network": perimeterNetworkSetType,
	}
	perimeterRouteAttrTypes = map[string]attr.Type{
		"domains":                types.SetType{ElemType: types.StringType},
		"cidrs":                  types.SetType{ElemType: types.StringType},
		"type":                   types.StringType,
		"secure_compute_network": perimeterNetworkSetType,
	}
	perimeterWorkloadObjectType = types.ObjectType{AttrTypes: perimeterWorkloadAttrTypes}
	perimeterRouteObjectType    = types.ObjectType{AttrTypes: perimeterRouteAttrTypes}
)

// perimeterTarget is where a route sends traffic.
type perimeterTarget struct {
	Type     string
	Networks []client.PerimeterSecureComputeNetwork
}

type perimeterWorkloadGroup struct {
	ProjectID     string
	AllProjects   bool
	WorkloadTypes []string
	Enforced      bool
}

type perimeterRule struct {
	Domains []string
	CIDRs   []string
	Target  perimeterTarget
}

// perimeterConfig is the normalized Perimeter configuration. Lists are sorted
// and empty lists are nil, so two configurations compare with reflect.DeepEqual.
type perimeterConfig struct {
	BlockAll       bool
	AllowedDomains []string
	DeniedDomains  []string
	AllowedCIDRs   []string
	DeniedCIDRs    []string
	Workloads      []perimeterWorkloadGroup
	DefaultRoute   perimeterTarget
	Routes         []perimeterRule
}

func perimeterSortedStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func sortedNetworks(in []client.PerimeterSecureComputeNetwork) []client.PerimeterSecureComputeNetwork {
	if len(in) == 0 {
		return nil
	}
	out := append([]client.PerimeterSecureComputeNetwork(nil), in...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Region != out[j].Region {
			return out[i].Region < out[j].Region
		}
		return out[i].NetworkID < out[j].NetworkID
	})
	return out
}

func perimeterTargetFromAPI(route client.PerimeterTrafficRoute) perimeterTarget {
	if route.SecureCompute != nil {
		return perimeterTarget{Type: perimeterRouteSecureCompute, Networks: sortedNetworks(route.SecureCompute.Networks)}
	}
	return perimeterTarget{Type: perimeterRouteDirectInternet}
}

func perimeterConfigFromAPI(p client.Perimeter) perimeterConfig {
	var cfg perimeterConfig
	if p.Policy != nil {
		switch {
		case p.Policy.Denied != nil:
			cfg.BlockAll = true
		case p.Policy.User != nil:
			domains := make([]string, 0, len(p.Policy.User.AllowedDomains))
			for domain := range p.Policy.User.AllowedDomains {
				domains = append(domains, domain)
			}
			cfg.AllowedDomains = perimeterSortedStrings(domains)
			cfg.DeniedDomains = perimeterSortedStrings(p.Policy.User.DeniedDomains)
			cfg.AllowedCIDRs = perimeterSortedStrings(p.Policy.User.AllowedCIDRs)
			cfg.DeniedCIDRs = perimeterSortedStrings(p.Policy.User.DeniedCIDRs)
		case p.Policy.Internet != nil:
			cfg.AllowedDomains = perimeterSortedStrings(p.Policy.Internet.AllowedDomains)
			cfg.AllowedCIDRs = perimeterSortedStrings(p.Policy.Internet.AllowedCIDRs)
			cfg.DeniedCIDRs = perimeterSortedStrings(p.Policy.Internet.DeniedCIDRs)
		}
	}

	groups := map[string]*perimeterWorkloadGroup{}
	var keys []string
	for _, w := range p.AuthorizedWorkloads {
		scope := perimeterWorkloadGroup{ProjectID: w.ProjectID, AllProjects: w.AllProjects, Enforced: w.AllProjects && w.Enforced}
		if w.AllProjects {
			scope.ProjectID = ""
		}
		key := perimeterWorkloadKey(scope)
		g, ok := groups[key]
		if !ok {
			g = &scope
			groups[key] = g
			keys = append(keys, key)
		}
		g.WorkloadTypes = append(g.WorkloadTypes, w.WorkloadType)
	}
	sort.Strings(keys)
	for _, key := range keys {
		g := groups[key]
		g.WorkloadTypes = perimeterSortedStrings(g.WorkloadTypes)
		cfg.Workloads = append(cfg.Workloads, *g)
	}

	cfg.DefaultRoute = perimeterTargetFromAPI(p.DefaultRoute)
	for _, rule := range p.Routes {
		r := perimeterRule{
			Domains: perimeterSortedStrings(rule.Match.Domains),
			CIDRs:   perimeterSortedStrings(rule.Match.CIDRs),
			Target:  perimeterTarget{Type: perimeterRouteDefault},
		}
		if rule.Route != nil {
			r.Target = perimeterTargetFromAPI(*rule.Route)
		}
		cfg.Routes = append(cfg.Routes, r)
	}
	sortPerimeterRules(cfg.Routes)
	return cfg
}

// perimeterRuleKey identifies a route rule by its content. Rules are evaluated
// by specificity, so they have no order of their own.
func perimeterRuleKey(r perimeterRule) string {
	networks := make([]string, 0, len(r.Target.Networks))
	for _, n := range r.Target.Networks {
		networks = append(networks, n.NetworkID+"@"+n.Region)
	}
	return strings.Join([]string{
		r.Target.Type,
		strings.Join(networks, ","),
		strings.Join(r.Domains, ","),
		strings.Join(r.CIDRs, ","),
	}, "|")
}

func sortPerimeterRules(rules []perimeterRule) {
	sort.Slice(rules, func(i, j int) bool {
		return perimeterRuleKey(rules[i]) < perimeterRuleKey(rules[j])
	})
}

func (t perimeterTarget) toAPI() client.PerimeterTrafficRoute {
	if t.Type == perimeterRouteSecureCompute {
		return client.PerimeterTrafficRoute{SecureCompute: &client.PerimeterSecureComputeRoute{Networks: t.Networks}}
	}
	return client.PerimeterTrafficRoute{DirectInternet: &client.PerimeterEmpty{}}
}

func (cfg perimeterConfig) policyToAPI() *client.PerimeterPolicy {
	if cfg.BlockAll {
		return &client.PerimeterPolicy{Denied: &client.PerimeterEmpty{}}
	}
	user := &client.PerimeterUserPolicy{
		AllowedCIDRs:  cfg.AllowedCIDRs,
		DeniedCIDRs:   cfg.DeniedCIDRs,
		DeniedDomains: cfg.DeniedDomains,
	}
	if len(cfg.AllowedDomains) > 0 {
		user.AllowedDomains = make(map[string]client.PerimeterEmpty, len(cfg.AllowedDomains))
		for _, domain := range cfg.AllowedDomains {
			user.AllowedDomains[domain] = client.PerimeterEmpty{}
		}
	}
	return &client.PerimeterPolicy{User: user}
}

func (cfg perimeterConfig) workloadsToAPI(ownerID string) []client.PerimeterAuthorizedWorkload {
	out := []client.PerimeterAuthorizedWorkload{}
	for _, g := range cfg.Workloads {
		for _, workloadType := range g.WorkloadTypes {
			out = append(out, client.PerimeterAuthorizedWorkload{
				OwnerID:      ownerID,
				ProjectID:    g.ProjectID,
				AllProjects:  g.AllProjects,
				WorkloadType: workloadType,
				Enforced:     g.Enforced,
			})
		}
	}
	return out
}

// enforced reports whether any workload type is enforced.
func (cfg perimeterConfig) enforced() bool {
	for _, g := range cfg.Workloads {
		if g.Enforced {
			return true
		}
	}
	return false
}

func (cfg perimeterConfig) routesToAPI() []client.PerimeterRouteRule {
	var out []client.PerimeterRouteRule
	for _, r := range cfg.Routes {
		rule := client.PerimeterRouteRule{Match: client.PerimeterRouteMatch{Domains: r.Domains, CIDRs: r.CIDRs}}
		if r.Target.Type == perimeterRouteDefault {
			rule.UseDefault = &client.PerimeterEmpty{}
		} else {
			route := r.Target.toAPI()
			rule.Route = &route
		}
		out = append(out, rule)
	}
	return out
}

func setStrings(ctx context.Context, set types.Set, diags *diag.Diagnostics) []string {
	if set.IsNull() || set.IsUnknown() {
		return nil
	}
	var out []string
	diags.Append(set.ElementsAs(ctx, &out, false)...)
	return perimeterSortedStrings(out)
}

func setNetworks(ctx context.Context, set types.Set, diags *diag.Diagnostics) []client.PerimeterSecureComputeNetwork {
	if set.IsNull() || set.IsUnknown() {
		return nil
	}
	var models []perimeterNetworkModel
	diags.Append(set.ElementsAs(ctx, &models, false)...)
	out := make([]client.PerimeterSecureComputeNetwork, 0, len(models))
	for _, m := range models {
		out = append(out, client.PerimeterSecureComputeNetwork{NetworkID: m.NetworkID.ValueString(), Region: m.Region.ValueString()})
	}
	return sortedNetworks(out)
}

func perimeterTargetFromModel(ctx context.Context, routeType types.String, networks types.Set, diags *diag.Diagnostics) perimeterTarget {
	t := perimeterTarget{Type: routeType.ValueString()}
	if t.Type == "" {
		t.Type = perimeterRouteDirectInternet
	}
	if t.Type == perimeterRouteSecureCompute {
		t.Networks = setNetworks(ctx, networks, diags)
	}
	return t
}

func perimeterRuleFromModel(ctx context.Context, m perimeterRouteModel, diags *diag.Diagnostics) perimeterRule {
	return perimeterRule{
		Domains: setStrings(ctx, m.Domains, diags),
		CIDRs:   setStrings(ctx, m.CIDRs, diags),
		Target:  perimeterTargetFromModel(ctx, m.Type, m.Networks, diags),
	}
}

func perimeterConfigFromModel(ctx context.Context, policy types.Object, workloads types.Set, defaultRoute types.Object, routes types.Set) (perimeterConfig, diag.Diagnostics) {
	var diags diag.Diagnostics
	var cfg perimeterConfig
	opts := basetypes.ObjectAsOptions{}

	if !policy.IsNull() && !policy.IsUnknown() {
		var m perimeterPolicyModel
		diags.Append(policy.As(ctx, &m, opts)...)
		cfg.BlockAll = m.BlockAll.ValueBool()
		cfg.AllowedDomains = setStrings(ctx, m.AllowedDomains, &diags)
		cfg.DeniedDomains = setStrings(ctx, m.DeniedDomains, &diags)
		cfg.AllowedCIDRs = setStrings(ctx, m.AllowedCIDRs, &diags)
		cfg.DeniedCIDRs = setStrings(ctx, m.DeniedCIDRs, &diags)
	}

	if !workloads.IsNull() && !workloads.IsUnknown() {
		var models []perimeterWorkloadModel
		diags.Append(workloads.ElementsAs(ctx, &models, false)...)
		for _, m := range models {
			cfg.Workloads = append(cfg.Workloads, perimeterWorkloadGroup{
				ProjectID:     m.ProjectID.ValueString(),
				AllProjects:   m.AllProjects.ValueBool(),
				WorkloadTypes: setStrings(ctx, m.WorkloadTypes, &diags),
				Enforced:      m.Enforced.ValueBool(),
			})
		}
		sort.Slice(cfg.Workloads, func(i, j int) bool {
			return perimeterWorkloadKey(cfg.Workloads[i]) < perimeterWorkloadKey(cfg.Workloads[j])
		})
	}

	cfg.DefaultRoute = perimeterTarget{Type: perimeterRouteDirectInternet}
	if !defaultRoute.IsNull() && !defaultRoute.IsUnknown() {
		var m perimeterDefaultRouteModel
		diags.Append(defaultRoute.As(ctx, &m, opts)...)
		cfg.DefaultRoute = perimeterTargetFromModel(ctx, m.Type, m.Networks, &diags)
	}

	if !routes.IsNull() && !routes.IsUnknown() {
		var models []perimeterRouteModel
		diags.Append(routes.ElementsAs(ctx, &models, false)...)
		for _, m := range models {
			cfg.Routes = append(cfg.Routes, perimeterRuleFromModel(ctx, m, &diags))
		}
		sortPerimeterRules(cfg.Routes)
	}
	return cfg, diags
}

// perimeterWorkloadKey identifies an authorized_workload block. All projects
// can have two: one enforced and one not.
func perimeterWorkloadKey(g perimeterWorkloadGroup) string {
	if g.AllProjects && g.Enforced {
		return "all/enforced"
	}
	if g.AllProjects {
		return "all"
	}
	return "project/" + g.ProjectID
}

// The value builders below keep the shape of prior (the plan or prior state)
// for empty values: a value that was null stays null and an empty collection
// stays empty. With full set, empty values are always rendered, which is how
// the data source reports them.

func stringSetValue(values []string, prior types.Set, full bool) types.Set {
	if len(values) == 0 && !full && prior.IsNull() {
		return types.SetNull(types.StringType)
	}
	elems := make([]attr.Value, 0, len(values))
	for _, v := range values {
		elems = append(elems, types.StringValue(v))
	}
	return types.SetValueMust(types.StringType, elems)
}

func networkSetValue(networks []client.PerimeterSecureComputeNetwork, prior types.Set, full bool) types.Set {
	if len(networks) == 0 && !full && prior.IsNull() {
		return types.SetNull(perimeterNetworkSetType.ElemType)
	}
	elems := make([]attr.Value, 0, len(networks))
	for _, n := range networks {
		elems = append(elems, types.ObjectValueMust(perimeterNetworkAttrTypes, map[string]attr.Value{
			"network_id": types.StringValue(n.NetworkID),
			"region":     types.StringValue(n.Region),
		}))
	}
	return types.SetValueMust(perimeterNetworkSetType.ElemType, elems)
}

func perimeterPolicyValue(ctx context.Context, cfg perimeterConfig, prior types.Object, full bool) (types.Object, diag.Diagnostics) {
	var diags diag.Diagnostics
	allowAll := !cfg.BlockAll && len(cfg.AllowedDomains)+len(cfg.DeniedDomains)+len(cfg.AllowedCIDRs)+len(cfg.DeniedCIDRs) == 0
	if allowAll && !full && prior.IsNull() {
		return types.ObjectNull(perimeterPolicyAttrTypes), diags
	}
	p := perimeterPolicyModel{
		BlockAll:       types.BoolNull(),
		AllowedDomains: types.SetNull(types.StringType),
		DeniedDomains:  types.SetNull(types.StringType),
		AllowedCIDRs:   types.SetNull(types.StringType),
		DeniedCIDRs:    types.SetNull(types.StringType),
	}
	if !prior.IsNull() && !prior.IsUnknown() {
		diags.Append(prior.As(ctx, &p, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true})...)
	}
	blockAll := types.BoolNull()
	if cfg.BlockAll || full || !p.BlockAll.IsNull() {
		blockAll = types.BoolValue(cfg.BlockAll)
	}
	value, d := types.ObjectValueFrom(ctx, perimeterPolicyAttrTypes, perimeterPolicyModel{
		BlockAll:       blockAll,
		AllowedDomains: stringSetValue(cfg.AllowedDomains, p.AllowedDomains, full),
		DeniedDomains:  stringSetValue(cfg.DeniedDomains, p.DeniedDomains, full),
		AllowedCIDRs:   stringSetValue(cfg.AllowedCIDRs, p.AllowedCIDRs, full),
		DeniedCIDRs:    stringSetValue(cfg.DeniedCIDRs, p.DeniedCIDRs, full),
	})
	diags.Append(d...)
	return value, diags
}

func perimeterWorkloadsValue(ctx context.Context, cfg perimeterConfig, prior types.Set, full bool) (types.Set, diag.Diagnostics) {
	var diags diag.Diagnostics
	if len(cfg.Workloads) == 0 && !full && prior.IsNull() {
		return types.SetNull(perimeterWorkloadObjectType), diags
	}
	models := make([]perimeterWorkloadModel, 0, len(cfg.Workloads))
	for _, g := range cfg.Workloads {
		m := perimeterWorkloadModel{
			ProjectID:     types.StringNull(),
			AllProjects:   types.BoolNull(),
			WorkloadTypes: stringSetValue(g.WorkloadTypes, types.SetNull(types.StringType), true),
			Enforced:      types.BoolValue(g.Enforced),
		}
		if g.AllProjects {
			m.AllProjects = types.BoolValue(true)
		} else {
			m.ProjectID = types.StringValue(g.ProjectID)
			if full {
				m.AllProjects = types.BoolValue(false)
			}
		}
		models = append(models, m)
	}
	value, d := types.SetValueFrom(ctx, perimeterWorkloadObjectType, models)
	diags.Append(d...)
	return value, diags
}

func perimeterDefaultRouteValue(ctx context.Context, cfg perimeterConfig, prior types.Object, full bool) (types.Object, diag.Diagnostics) {
	var diags diag.Diagnostics
	if cfg.DefaultRoute.Type == perimeterRouteDirectInternet && !full && prior.IsNull() {
		return types.ObjectNull(perimeterDefaultRouteAttrTypes), diags
	}
	p := perimeterDefaultRouteModel{Networks: types.SetNull(perimeterNetworkSetType.ElemType)}
	if !prior.IsNull() && !prior.IsUnknown() {
		diags.Append(prior.As(ctx, &p, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true})...)
	}
	value, d := types.ObjectValueFrom(ctx, perimeterDefaultRouteAttrTypes, perimeterDefaultRouteModel{
		Type:     types.StringValue(cfg.DefaultRoute.Type),
		Networks: networkSetValue(cfg.DefaultRoute.Networks, p.Networks, full),
	})
	diags.Append(d...)
	return value, diags
}

// matchPriorRoutes pairs each rule with the prior route of the same content, so
// its empty values keep their shape. Routes whose prior content is not known
// yet, such as a network ID from another resource, pair with the remaining
// prior routes in order.
func matchPriorRoutes(ctx context.Context, rules []perimeterRule, prior types.Set, diags *diag.Diagnostics) []perimeterRouteModel {
	empty := perimeterRouteModel{
		Domains:  types.SetNull(types.StringType),
		CIDRs:    types.SetNull(types.StringType),
		Networks: types.SetNull(perimeterNetworkSetType.ElemType),
	}
	out := make([]perimeterRouteModel, len(rules))
	for i := range out {
		out[i] = empty
	}
	if prior.IsNull() || prior.IsUnknown() {
		return out
	}
	var priorModels []perimeterRouteModel
	diags.Append(prior.ElementsAs(ctx, &priorModels, false)...)
	used := make([]bool, len(priorModels))
	matched := make([]bool, len(rules))
	for i, rule := range rules {
		key := perimeterRuleKey(rule)
		for j, m := range priorModels {
			if !used[j] && perimeterRuleKey(perimeterRuleFromModel(ctx, m, diags)) == key {
				out[i], used[j], matched[i] = m, true, true
				break
			}
		}
	}
	j := 0
	for i := range rules {
		if matched[i] {
			continue
		}
		for j < len(priorModels) && used[j] {
			j++
		}
		if j < len(priorModels) {
			out[i], used[j] = priorModels[j], true
		}
	}
	return out
}

func perimeterRoutesValue(ctx context.Context, cfg perimeterConfig, prior types.Set, full bool) (types.Set, diag.Diagnostics) {
	var diags diag.Diagnostics
	if len(cfg.Routes) == 0 && !full && prior.IsNull() {
		return types.SetNull(perimeterRouteObjectType), diags
	}
	priors := matchPriorRoutes(ctx, cfg.Routes, prior, &diags)
	models := make([]perimeterRouteModel, 0, len(cfg.Routes))
	for i, r := range cfg.Routes {
		p := priors[i]
		models = append(models, perimeterRouteModel{
			Domains:  stringSetValue(r.Domains, p.Domains, full),
			CIDRs:    stringSetValue(r.CIDRs, p.CIDRs, full),
			Type:     types.StringValue(r.Target.Type),
			Networks: networkSetValue(r.Target.Networks, p.Networks, full),
		})
	}
	value, d := types.SetValueFrom(ctx, perimeterRouteObjectType, models)
	diags.Append(d...)
	return value, diags
}
