package playback

// EffectFrequencies returns the EQ band centers in Hz, in Gains order.
func EffectFrequencies() [5]float64 { return [5]float64{80, 250, 1000, 4000, 12000} }
