package entityhealth

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSchedule(t *testing.T) {
	schedule := Schedule{Anchor: testActivation}

	t.Run("the first window is due a full window and the ingestion delay after activation", func(t *testing.T) {
		require.Equal(t, at(10, 12), schedule.NextDue(testActivation))
		_, due := schedule.LatestWindow(at(10, 12).Add(-time.Nanosecond))
		require.False(t, due)

		window, due := schedule.LatestWindow(at(10, 12))
		require.True(t, due)
		require.Equal(t, Window{Start: at(10, 0), End: at(10, 10)}, window)
		require.Equal(t, at(10, 5), window.Middle())
		require.Equal(t, at(10, 30), window.ValidUntil())
	})

	t.Run("each poll is due ten minutes after the last", func(t *testing.T) {
		require.Equal(t, at(10, 22), schedule.NextDue(at(10, 12)))
		window, _ := schedule.LatestWindow(at(10, 22))
		require.Equal(t, Window{Start: at(10, 10), End: at(10, 20)}, window)
	})

	t.Run("a late worker reads only the latest due window", func(t *testing.T) {
		window, due := schedule.LatestWindow(at(11, 2))
		require.True(t, due)
		require.Equal(t, Window{Start: at(10, 50), End: at(11, 0)}, window)
		require.Equal(t, at(11, 12), schedule.NextDue(at(11, 2)))

		window, _ = schedule.LatestWindow(at(10, 39))
		require.Equal(t, Window{Start: at(10, 20), End: at(10, 30)}, window, "missed windows are skipped, not drifted")
		require.Equal(t, at(10, 42), schedule.NextDue(at(10, 39)))
	})

	t.Run("an edit anchors a new schedule", func(t *testing.T) {
		edited := Schedule{Anchor: at(11, 5)}
		require.Equal(t, at(11, 17), edited.NextDue(at(11, 5)))
		window, _ := edited.LatestWindow(at(11, 17))
		require.Equal(t, Window{Start: at(11, 5), End: at(11, 15)}, window)
	})

	t.Run("a time before activation is due at the first window", func(t *testing.T) {
		require.Equal(t, at(10, 12), schedule.NextDue(at(9, 30)))
		_, due := schedule.LatestWindow(at(9, 30))
		require.False(t, due)
	})
}
