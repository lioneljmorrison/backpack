package search

// Damaged says whether anything still waits for repair.
func (x *Index) Damaged() bool { return x.damaged() }
