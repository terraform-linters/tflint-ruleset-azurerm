package rules

import (
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/terraform-linters/tflint-plugin-sdk/hclext"
	"github.com/terraform-linters/tflint-plugin-sdk/logger"
	"github.com/terraform-linters/tflint-plugin-sdk/tflint"
	"github.com/terraform-linters/tflint-ruleset-azurerm/project"
	"github.com/zclconf/go-cty/cty"
)

// AzurermAppServiceAppInsightsHiddenLinkRule checks whether lifecycle ignore_changes includes hidden-link tags when Application Insights is configured
type AzurermAppServiceAppInsightsHiddenLinkRule struct {
	tflint.DefaultRule
}

const (
	appServiceIgnoreChangesAttrName              = "ignore_changes"
	appServiceAppSettingsAttrName                = "app_settings"
	appServiceSiteConfigAttrName                 = "site_config"
	appServiceAppInsightsConnectionKey           = "APPLICATIONINSIGHTS_CONNECTION_STRING"
	appServiceAppInsightsInstrumentKey           = "APPINSIGHTS_INSTRUMENTATIONKEY"
	appServiceSiteConfigAppInsightsConnectionKey = "application_insights_connection_string"
	appServiceSiteConfigAppInsightsKey           = "application_insights_key"
)

var appServiceRequiredHiddenLinkTags = []string{
	"hidden-link: /app-insights-conn-string",
	"hidden-link: /app-insights-instrumentation-key",
	"hidden-link: /app-insights-resource-id",
}

var appServiceResourceTypes = []string{
	"azurerm_function_app_flex_consumption",
	"azurerm_linux_web_app",
	"azurerm_linux_web_app_slot",
	"azurerm_windows_web_app",
	"azurerm_windows_web_app_slot",
	"azurerm_linux_function_app",
	"azurerm_linux_function_app_slot",
	"azurerm_windows_function_app",
	"azurerm_windows_function_app_slot",
}

// NewAzurermAppServiceAppInsightsHiddenLinkRule returns new rule for checking Application Insights hidden-link configuration
func NewAzurermAppServiceAppInsightsHiddenLinkRule() *AzurermAppServiceAppInsightsHiddenLinkRule {
	return &AzurermAppServiceAppInsightsHiddenLinkRule{}
}

// Name returns the rule name
func (r *AzurermAppServiceAppInsightsHiddenLinkRule) Name() string {
	return "azurerm_app_service_app_insights_hidden_link"
}

// Enabled returns whether the rule is enabled by default
func (r *AzurermAppServiceAppInsightsHiddenLinkRule) Enabled() bool {
	return true
}

// Severity returns the rule severity
func (r *AzurermAppServiceAppInsightsHiddenLinkRule) Severity() tflint.Severity {
	return tflint.WARNING
}

// Link returns the rule reference link
func (r *AzurermAppServiceAppInsightsHiddenLinkRule) Link() string {
	return project.ReferenceLink(r.Name())
}

// checkResourceType checks a specific resource type for Application Insights hidden-link configuration
func (r *AzurermAppServiceAppInsightsHiddenLinkRule) checkResourceType(runner tflint.Runner, resourceType string) error {
	resources, err := runner.GetResourceContent(resourceType, &hclext.BodySchema{
		Attributes: []hclext.AttributeSchema{
			{Name: appServiceAppSettingsAttrName},
		},
		Blocks: []hclext.BlockSchema{
			{
				Type: "lifecycle",
				Body: &hclext.BodySchema{
					Attributes: []hclext.AttributeSchema{
						{Name: appServiceIgnoreChangesAttrName},
					},
				},
			},
			{
				Type: appServiceSiteConfigAttrName,
				Body: &hclext.BodySchema{
					Attributes: []hclext.AttributeSchema{
						{Name: appServiceSiteConfigAppInsightsConnectionKey},
						{Name: appServiceSiteConfigAppInsightsKey},
					},
				},
			},
		},
	}, &tflint.GetModuleContentOption{
		ExpandMode: tflint.ExpandModeNone,
	})

	if err != nil {
		return err
	}

	for _, resource := range resources.Blocks {
		logger.Debug("checking", "resource type", resource.Labels[0], "resource name", resource.Labels[1])

		// Check if Application Insights is configured
		hasAppInsights := false

		// Check in app_settings
		if appSettingsAttr, exists := resource.Body.Attributes[appServiceAppSettingsAttrName]; exists {
			// Only the setting names matter. The values usually reference an
			// azurerm_application_insights resource, so they are unknown here.
			err := runner.EvaluateExpr(appSettingsAttr.Expr, func(val cty.Value) error {
				val, _ = val.UnmarkDeep()
				if !val.IsKnown() || val.IsNull() || !val.CanIterateElements() {
					return nil
				}
				for it := val.ElementIterator(); it.Next(); {
					key, _ := it.Element()
					if !key.IsKnown() || key.IsNull() || key.Type() != cty.String {
						continue
					}
					if strings.EqualFold(key.AsString(), appServiceAppInsightsConnectionKey) || strings.EqualFold(key.AsString(), appServiceAppInsightsInstrumentKey) {
						hasAppInsights = true
						break
					}
				}
				return nil
			}, nil)

			if err != nil {
				return err
			}
		}

		// Check in site_config block
		if !hasAppInsights {
			for _, block := range resource.Body.Blocks {
				if block.Type == appServiceSiteConfigAttrName {
					// Check for application_insights_connection_string
					if attr, exists := block.Body.Attributes[appServiceSiteConfigAppInsightsConnectionKey]; exists {
						err := runner.EvaluateExpr(attr.Expr, func(val cty.Value) error {
							hasAppInsights = appServiceAppInsightsValueSet(val)
							return nil
						}, nil)
						if err != nil {
							return err
						}
					}

					// Check for application_insights_key
					if !hasAppInsights {
						if attr, exists := block.Body.Attributes[appServiceSiteConfigAppInsightsKey]; exists {
							err := runner.EvaluateExpr(attr.Expr, func(val cty.Value) error {
								hasAppInsights = appServiceAppInsightsValueSet(val)
								return nil
							}, nil)
							if err != nil {
								return err
							}
						}
					}
					break
				}
			}
		}

		// If Application Insights is not configured, skip this resource
		if !hasAppInsights {
			logger.Debug("no Application Insights configuration found", "resource type", resource.Labels[0], "resource name", resource.Labels[1])
			continue
		}

		// Check if lifecycle block exists and contains proper ignore_changes
		hasProperIgnoreChanges := false

		for _, block := range resource.Body.Blocks {
			if block.Type == "lifecycle" {
				if ignoreChangesAttr, ok := block.Body.Attributes[appServiceIgnoreChangesAttrName]; ok {
					// Check if ignore_changes = all (keyword)
					if keyword := hcl.ExprAsKeyword(ignoreChangesAttr.Expr); keyword == "all" {
						hasProperIgnoreChanges = true
						break
					}

					// Parse the ignore_changes expression to find ignored tag keys
					foundTags := 0
					tagsIgnored := false
					if exprs, diags := hcl.ExprList(ignoreChangesAttr.Expr); !diags.HasErrors() {
						for _, expr := range exprs {
							if traversal, diags := hcl.AbsTraversalForExpr(expr); diags == nil {
								if len(traversal) == 1 {
									if root, ok := traversal[0].(hcl.TraverseRoot); ok && root.Name == "tags" {
										tagsIgnored = true
										break
									}
								} else if len(traversal) == 2 {
									if root, ok := traversal[0].(hcl.TraverseRoot); ok && root.Name == "tags" {
										if index, ok := traversal[1].(hcl.TraverseIndex); ok && index.Key.Type() == cty.String {
											tagKey := index.Key.AsString()
											for _, requiredTag := range appServiceRequiredHiddenLinkTags {
												if tagKey == requiredTag {
													foundTags++
													break
												}
											}
										}
									}
								}
							}
						}
					}
					if tagsIgnored || foundTags == len(appServiceRequiredHiddenLinkTags) {
						hasProperIgnoreChanges = true
					}
					break
				}
			}
		}

		// Emit issue if Application Insights is configured but hidden-link tags are not properly ignored
		if !hasProperIgnoreChanges {
			issue := "Application Insights hidden-link tags should be included in ignore_changes"
			if err := runner.EmitIssue(r, issue, resource.DefRange); err != nil {
				return err
			}
		}
	}

	return nil
}

// appServiceAppInsightsValueSet reports whether a site_config Application Insights
// argument is set. An unknown value, such as a reference to an
// azurerm_application_insights resource, counts as set.
func appServiceAppInsightsValueSet(val cty.Value) bool {
	val, _ = val.UnmarkDeep()
	if val.IsNull() {
		return false
	}
	if !val.IsKnown() {
		return true
	}
	return val.Type() == cty.String && val.AsString() != ""
}

// Check checks whether hidden-link tags are ignored when Application Insights is configured
func (r *AzurermAppServiceAppInsightsHiddenLinkRule) Check(runner tflint.Runner) error {
	for _, resourceType := range appServiceResourceTypes {
		if err := r.checkResourceType(runner, resourceType); err != nil {
			return err
		}
	}

	return nil
}
