package project

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

// S3Read is the subset that can be reproduced for a read-only SDK request.
// Keep credential values out of the parsed project and the daemon protocol.
type S3Read struct {
	Region, Profile, Endpoint            string
	Role, Session                        string
	PathStyle, SkipMetadata, Unsupported bool
}

func s3ReadOptions(body hcl.Body) S3Read {
	unsupported := S3Read{Unsupported: true}
	attrs, diags := body.JustAttributes()
	if diags.HasErrors() {
		return unsupported
	}
	// Do not silently ignore account restrictions, inline credentials or
	// unsupported role settings. Terraform still handles normal user runs.
	for key := range attrs {
		switch key {
		case "region", "profile", "bucket", "key", "workspace_key_prefix", "use_lockfile", "dynamodb_table",
			"encrypt", "kms_key_id", "acl", "use_path_style", "force_path_style", "endpoint", "endpoints",
			"skip_credentials_validation", "skip_region_validation", "skip_requesting_account_id",
			"skip_metadata_api_check", "skip_s3_checksum", "assume_role", "max_retries", "retry_mode":
		default:
			return unsupported
		}
	}
	v, err := values(body, "region", "profile", "use_path_style", "force_path_style", "endpoint", "skip_metadata_api_check")
	if err != nil {
		return unsupported
	}
	conf := S3Read{Region: v["region"], Profile: v["profile"], Endpoint: v["endpoint"],
		PathStyle: v["use_path_style"] == "true" || v["force_path_style"] == "true", SkipMetadata: v["skip_metadata_api_check"] == "true"}
	for _, name := range []string{"endpoints", "assume_role"} {
		attr := attrs[name]
		if attr == nil {
			continue
		}
		obj, d := attr.Expr.Value(nil)
		if d.HasErrors() || obj.IsNull() || !obj.IsWhollyKnown() || !obj.Type().IsObjectType() {
			return unsupported
		}
		for key, item := range obj.AsValueMap() {
			if item.IsNull() || item.Type() != cty.String {
				return unsupported
			}
			switch name + "." + key {
			case "endpoints.s3":
				conf.Endpoint = item.AsString()
			case "endpoints.dynamodb":
			case "assume_role.role_arn":
				conf.Role = item.AsString()
			case "assume_role.session_name":
				conf.Session = item.AsString()
			default:
				return unsupported
			}
		}
		if name == "assume_role" && conf.Role == "" {
			return unsupported
		}
	}
	return conf
}
