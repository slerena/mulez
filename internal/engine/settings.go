package engine

import (
	"mulez/internal/settings"
	"time"
)

// ApplySettings updates the settings that can change while the daemon is
// running. It returns the fields that need a restart.
func (e *Engine) ApplySettings(st settings.Settings) []string {
	var restart []string
	e.mu.Lock()
	if st.ListenAddr != "" && st.ListenAddr != e.cfg.ListenAddr {
		restart = append(restart, "listen_addr")
	}
	if st.UDPPort != 0 && st.UDPPort != e.cfg.UDPPort {
		restart = append(restart, "udp_port")
	}
	if st.ClientName != "" {
		e.cfg.ClientName = st.ClientName
	}
	if st.DownloadDir != "" {
		e.cfg.DownloadDir = st.DownloadDir
	}
	if st.TempDir != "" {
		e.cfg.TempDir = st.TempDir
	}
	if st.MaxPeersPerFile > 0 {
		e.cfg.MaxPeersPerFile = st.MaxPeersPerFile
	}
	if st.MaxIncomingConns > 0 {
		e.cfg.MaxIncomingConns = st.MaxIncomingConns
	}
	if st.MaxIncomingPerIP > 0 {
		e.cfg.MaxIncomingPerIP = st.MaxIncomingPerIP
	}
	if st.MaxUploadSlots > 0 {
		e.cfg.MaxUploadSlots = st.MaxUploadSlots
	}
	if st.MaxUploadsPerIP > 0 {
		e.cfg.MaxUploadsPerIP = st.MaxUploadsPerIP
	}
	if st.ReaskIntervalSeconds >= 10 {
		e.cfg.ReaskInterval = time.Duration(st.ReaskIntervalSeconds) * time.Second
	}
	e.cfg.DisableSharing = !st.ShareCompleted
	e.cfg.PowerShare = st.PowerShare
	e.cfg.CreditsRequireSUI = st.CreditsRequireSUI
	e.mu.Unlock()

	e.powerShareEnabled.Store(st.PowerShare)
	if e.credits != nil {
		e.credits.SetRequireSUI(st.CreditsRequireSUI)
	}

	e.downLimiter.setKBps(st.DownloadLimitKBps)
	e.upLimiter.setKBps(st.UploadLimitKBps)
	return restart
}
