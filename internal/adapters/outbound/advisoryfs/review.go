package advisoryfs

// PutReview writes a review lane's note to <clone>/.loops/advisory/review.md,
// the way PutTicket writes the ticket.
func (f *Files) PutReview(clone, body string) error { return f.putLane(clone, "review.md", body) }
