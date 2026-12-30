package main

import "unicode/utf8"

func (p printer) greeting(location string) {
	product := "Stacksmith " + clean(version)
	title := product + p.sep() + location
	if utf8.RuneCountInString(title) > p.width {
		// Keep the context together and avoid a dangling separator.
		p.title(product)
		p.title(location)
		return
	}
	p.title(title)
}
