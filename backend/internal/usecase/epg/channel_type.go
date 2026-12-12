package epg

// channelTypeDefaults は、チャンネル種別の表示名と並び順の既定値。
// sortOrder が nil の種別は、既定値のある種別より後ろに、DB が 100 から足した順に 10 ずつ並べる (EnsureChannelType)。
type channelTypeDefaults struct {
	displayName string
	sortOrder   *int32
}

// defaultChannelType は、種別の表示名と並び順の既定値を返す (設計書 3.1)。
// GR、BS、CS、SKY、BS4K のほかは、種別の文字列をそのまま表示名にする。
func defaultChannelType(channelType string) channelTypeDefaults {
	switch channelType {
	case "GR":
		return channelTypeDefaults{displayName: "地上波", sortOrder: new(int32(10))}
	case "BS":
		return channelTypeDefaults{displayName: "BS", sortOrder: new(int32(20))}
	case "CS":
		return channelTypeDefaults{displayName: "CS", sortOrder: new(int32(30))}
	case "SKY":
		return channelTypeDefaults{displayName: "スカパー！", sortOrder: new(int32(40))}
	case "BS4K":
		return channelTypeDefaults{displayName: "BS4K", sortOrder: new(int32(50))}
	default:
		return channelTypeDefaults{displayName: channelType, sortOrder: nil}
	}
}
