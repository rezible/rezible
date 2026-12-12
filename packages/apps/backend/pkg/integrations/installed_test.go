package integrations

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/rezible/rezible/test"
)

type InstalledSuite struct {
	test.Suite
}

func TestInstalledSuite(t *testing.T) {
	suite.Run(t, &InstalledSuite{Suite: test.NewSuite()})
}

func (s *InstalledSuite) TestReadStep() {
	end := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	start := end.Add(-time.Hour)

	s.Run("a fractional step below the minimum is raised and recorded", func() {
		step, limit := ReadStep(start, end, 11500*time.Millisecond)

		s.Equal(12*time.Second, step)
		s.Equal("step raised from 11.5s to 12s to stay within 300 points", limit)
	})

	s.Run("a fractional step above the minimum is rounded up without a limit", func() {
		step, limit := ReadStep(start, end, 12500*time.Millisecond)

		s.Equal(13*time.Second, step)
		s.Empty(limit)
	})
}
