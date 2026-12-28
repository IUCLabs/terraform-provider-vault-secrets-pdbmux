package provider

import (
	"context"
	"crypto/x509"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// The rules below mirror the engine's path_roles.go so a role it would refuse
// fails at plan instead of apply.
var (
	validOperations   = []string{"ca-clean", "clean", "deactivate", "delete"}
	cleanOperations   = []string{"ca-clean", "clean"}
	certnameRE        = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]*[a-z0-9])?$`)
	certnamePatternRE = regexp.MustCompile(`^[a-z0-9._*?\[\]\\!^-]+$`)
	roleNameRE        = regexp.MustCompile(`^\w(([\w.@-]+)?\w)?$`)
)

const maxLabelLength = 256

type stringCheck struct {
	description string
	check       func(string) error
}

func (v stringCheck) Description(context.Context) string         { return v.description }
func (v stringCheck) MarkdownDescription(context.Context) string { return v.description }

func (v stringCheck) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if err := v.check(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", err.Error())
	}
}

func checkTrimmed(s string) error {
	if s == "" {
		return fmt.Errorf("must not be empty")
	}
	if strings.TrimSpace(s) != s {
		return fmt.Errorf("%q must not have leading or trailing whitespace", s)
	}
	return nil
}

func checkMountPath(s string) error {
	if s == "" {
		return fmt.Errorf("mount path must not be empty")
	}
	if strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") {
		return fmt.Errorf("mount path %q must not have a leading or trailing '/'", s)
	}
	return nil
}

func checkRoleName(s string) error {
	if s != strings.ToLower(s) {
		return fmt.Errorf("role name %q must be lower case", s)
	}
	if !roleNameRE.MatchString(s) {
		return fmt.Errorf("role name %q must be word characters, '.', '@' or '-', starting and ending with a word character", s)
	}
	return nil
}

func checkCertnamePattern(p string) error {
	if err := checkTrimmed(p); err != nil {
		return err
	}
	if p != strings.ToLower(p) {
		return fmt.Errorf("certname pattern %q must be lower case (the engine lower-cases it on write)", p)
	}
	if !certnamePatternRE.MatchString(p) {
		return fmt.Errorf(`certname pattern %q may only contain a-z, 0-9, '.', '_', '-' and the glob characters *?[]\!^`, p)
	}
	if _, err := path.Match(p, ""); err != nil {
		return fmt.Errorf("certname pattern %q is not a valid glob", p)
	}
	return nil
}

func checkLabel(s string) error {
	if strings.TrimSpace(s) != s {
		return fmt.Errorf("label must not have leading or trailing whitespace")
	}
	if len(s) > maxLabelLength || strings.ContainsFunc(s, unicode.IsControl) {
		return fmt.Errorf("label must be at most %d bytes with no control characters", maxLabelLength)
	}
	return nil
}

func validCertname(name string) bool {
	return certnameRE.MatchString(name) && !strings.Contains(name, "..")
}

// cleanSafePattern reports whether p is narrow enough to carry ca-clean or
// clean: a literal certname, or a glob ending in a literal domain of at least
// two labels.
func cleanSafePattern(p string) bool {
	last := strings.LastIndexAny(p, `*?[]\`)
	if last < 0 {
		return validCertname(p)
	}
	suffix, ok := strings.CutPrefix(p[last+1:], ".")
	if !ok {
		return false
	}
	labels := strings.Split(suffix, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if !validCertname(l) {
			return false
		}
	}
	return true
}

func hasCleanOperation(ops []string) bool {
	return slices.ContainsFunc(ops, func(op string) bool { return slices.Contains(cleanOperations, op) })
}

func checkBaseURL(raw string, allowInsecureHTTP bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("base_url is not a valid URL: %w", err)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowInsecureHTTP {
			return fmt.Errorf("base_url must use https (set allow_insecure_http = true to permit http)")
		}
	default:
		return fmt.Errorf("base_url scheme must be https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("base_url must include a host")
	}
	return nil
}

func checkCACert(s string) error {
	if !x509.NewCertPool().AppendCertsFromPEM([]byte(s)) {
		return fmt.Errorf("ca_cert is not a valid PEM certificate bundle")
	}
	return nil
}
