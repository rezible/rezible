package db

import "github.com/rezible/rezible/test"

// dbTestSuite is embedded by every suite in the package. Its methods construct the fixtures and records that
// several suites share; a suite's own fixtures are constructed by its own methods.
type dbTestSuite struct {
	test.Suite
}
