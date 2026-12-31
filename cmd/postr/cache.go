package main

import "github.com/nkapila6/postr/internal/instagram"

type igCached struct {
	Media       []instagram.Media
	Used, Total int
}
