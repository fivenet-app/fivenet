package settings

import (
	"testing"

	pbsettings "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/settings"
	errorssettings "github.com/fivenet-app/fivenet/v2026/services/settings/errors"
	"github.com/stretchr/testify/require"
)

func TestJobDiscordSettingsDisabled(t *testing.T) {
	t.Parallel()
	s := &Server{}
	_, err := s.GetJobDiscordSettings(t.Context(), &pbsettings.GetJobDiscordSettingsRequest{})
	require.Equal(t, errorssettings.ErrDiscordNotEnabled, err)
	_, err = s.SetJobDiscordSettings(t.Context(), &pbsettings.SetJobDiscordSettingsRequest{})
	require.Equal(t, errorssettings.ErrDiscordNotEnabled, err)
}
