package app

// Joined is joined for the tests outside the package.
func (f *SingleFlight[T]) Joined(key string) int { return f.joined(key) }
