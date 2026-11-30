package backup

import (
	"fmt"
	"regexp"
	"sort"
)

// ValidationError is a target setting the admin has to correct. Code names the
// problem (stable, used by the web interface to translate it), Params carries
// the values its text mentions, Message is the English text.
type ValidationError struct {
	Code    string
	Params  map[string]any
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// validationText is the English text per code, {name} marking a value from
// Params. The HTTP API registers these codes as its own (httpapi/errors.go), so
// every one needs a translation in the interface.
var validationText = map[string]string{
	"target_folder_invalid":       "folder may only contain letters, digits, spaces and . _ - /",
	"target_endpoint_invalid":     "endpoint must look like https://host:port",
	"target_bucket_invalid":       "bucket name must be 3-63 lowercase letters, digits, dots or hyphens",
	"target_ca_cert_invalid":      "CA certificate must be a PEM certificate (-----BEGIN CERTIFICATE-----)",
	"target_ca_cert_unreadable":   "CA certificate cannot be read: {detail}",
	"target_region_invalid":       "region must not contain spaces or slashes",
	"target_s3_keys_required":     "access key and secret key are required",
	"target_host_invalid":         "host must be a hostname or IP address",
	"target_port_invalid":         "port must be between 1 and 65535",
	"target_user_required":        "user is required",
	"target_host_key_required":    "host key is required: one line from `ssh-keyscan <host>`",
	"target_sftp_secret_required": "a password or a private key is required",
	"target_kind_unknown":         "unknown target kind \"{kind}\" (s3, sftp)",
	"target_passphrase_too_short": "encryption passphrase must be at least {min} characters",
}

// ValidationTexts returns the code-to-text table (a copy), sorted by code.
func ValidationTexts() (codes []string, texts map[string]string) {
	texts = make(map[string]string, len(validationText))
	for c, t := range validationText {
		texts[c] = t
		codes = append(codes, c)
	}
	sort.Strings(codes)
	return codes, texts
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

func invalid(code string, params map[string]any) error {
	text := placeholder.ReplaceAllStringFunc(validationText[code], func(whole string) string {
		if v, ok := params[whole[1:len(whole)-1]]; ok {
			return fmt.Sprint(v)
		}
		return whole
	})
	return &ValidationError{Code: code, Params: params, Message: text}
}
