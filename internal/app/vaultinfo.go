package app

// VaultInfo — где хранится мастер-ключ (для предупреждения в разделе «Ключи»).
type VaultInfo struct {
	KeySource string `json:"key_source"` // "keyring" | "file" | "" до запуска
	KeyFile   string `json:"key_file"`
}

func (a *App) GetVaultInfo() VaultInfo {
	if a.vault == nil {
		return VaultInfo{}
	}
	info := VaultInfo{KeySource: string(a.keySource)}
	if info.KeySource == "file" {
		info.KeyFile = a.keyFile
	}
	return info
}
