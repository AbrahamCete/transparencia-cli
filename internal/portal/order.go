package portal

import "cmp"

// The comparisons below cover every column, so rows that compare as equal are identical. Each
// one starts like the portal's own order, as far as the published columns allow. Missing
// values come last.

func ascending[V cmp.Ordered](a, b *V) int {
	if a == nil || b == nil {
		return missingLast(a == nil, b == nil)
	}
	return cmp.Compare(*a, *b)
}

func descending[V cmp.Ordered](a, b *V) int {
	if a == nil || b == nil {
		return missingLast(a == nil, b == nil)
	}
	return cmp.Compare(*b, *a)
}

func trueFirst(a, b *bool) int {
	switch {
	case a == nil || b == nil:
		return missingLast(a == nil, b == nil)
	case *a == *b:
		return 0
	case *a:
		return -1
	}
	return 1
}

func missingLast(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func compareSalaries(a, b Salary) int {
	return cmp.Or(descending(a.Year, b.Year), ascending(a.Ministry, b.Ministry), ascending(a.Body, b.Body),
		ascending(a.Position, b.Position), descending(a.Amount, b.Amount))
}

func compareAgreements(a, b Agreement) int {
	return cmp.Or(trueFirst(a.Active, b.Active), ascending(a.Type, b.Type), ascending(a.Ministry, b.Ministry), ascending(a.Title, b.Title))
}

func compareAuthorisations(a, b Authorisation) int {
	return cmp.Or(descending(a.AuthorisedDate, b.AuthorisedDate), ascending(a.Name, b.Name), descending(a.LeftOffice, b.LeftOffice),
		ascending(a.Position, b.Position), ascending(a.Ministry, b.Ministry), ascending(a.Company, b.Company))
}

func compareSeverance(a, b Severance) int {
	return cmp.Or(descending(a.LeftOffice, b.LeftOffice), ascending(a.Name, b.Name), ascending(a.Position, b.Position),
		ascending(a.Ministry, b.Ministry), ascending(a.Start, b.Start), ascending(a.End, b.End),
		descending(a.Monthly, b.Monthly), descending(a.Total, b.Total))
}
