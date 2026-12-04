package providers

// optionalTemperature maps the configured temperature onto a request field.
// A negative value is config.TemperatureOmitted: the provider's own default
// must apply, so nothing is sent. Zero is a real temperature and travels like
// any other, which is why the field cannot rely on JSON `omitempty` alone.
func optionalTemperature(temperature float64) *float64 {
	if temperature < 0 {
		return nil
	}
	return &temperature
}
