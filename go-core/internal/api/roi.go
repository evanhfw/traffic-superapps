package api

// ValidateRoiConfig validates a raw roi_config JSON document against spec §6.6.
// A non-nil error means the API must answer HTTP 400.
func ValidateRoiConfig(raw []byte) error {
	panic("not implemented")
}
