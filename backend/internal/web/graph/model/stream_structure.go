package model

import (
	"encoding/json"
	"fmt"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// terrestrialFrequencyUnitsPerMHz は、地上分配システム記述子の周波数の単位 (1/7 MHz) で、1 MHz に当たる数。
const terrestrialFrequencyUnitsPerMHz = 7

// StreamStructure は、録画に記録した TS のストリームの構成を返す (#2790)。gqlgen が Recording.streamStructure に使う。
// 記録がなければ nil を返す。IsNode と同じく値のレシーバーにする。
func (r Recording) StreamStructure() (*StreamStructure, error) {
	var none *StreamStructure
	if len(r.StreamStructureJSON) == 0 {
		return none, nil
	}
	var structure ts.StreamStructure
	if err := json.Unmarshal(r.StreamStructureJSON, &structure); err != nil {
		return nil, fmt.Errorf("failed to decode the stream structure: %w", err)
	}
	result := &StreamStructure{
		TransportStreamID: nil, Programs: make([]*StreamStructureProgram, 0, len(structure.Programs)),
		Network: structureNetwork(structure.Network), Services: make([]*StreamStructureService, 0, len(structure.Services)),
		Broadcaster: structureBroadcaster(structure.Broadcaster),
	}
	if structure.TransportStreamID != nil {
		result.TransportStreamID = new(int(*structure.TransportStreamID))
	}
	for _, program := range structure.Programs {
		p := &StreamStructureProgram{
			Number: int(program.Number), PmtPid: int(program.PMTPID), PcrPid: int(program.PCRPID),
			Cas: make([]*StreamStructureCa, 0, len(program.CAs)), Streams: make([]*StreamStructureStream, 0, len(program.Streams)),
		}
		for _, ca := range program.CAs {
			p.Cas = append(p.Cas, &StreamStructureCa{SystemID: int(ca.SystemID), Pid: int(ca.PID)})
		}
		for _, stream := range program.Streams {
			s := &StreamStructureStream{Pid: int(stream.PID), StreamType: int(stream.StreamType), ComponentTag: nil}
			if stream.ComponentTag != nil {
				s.ComponentTag = new(int(*stream.ComponentTag))
			}
			p.Streams = append(p.Streams, s)
		}
		result.Programs = append(result.Programs, p)
	}
	for _, service := range structure.Services {
		s := &StreamStructureService{
			ServiceID: int(service.ServiceID), ServiceType: nil, ProviderName: service.ProviderName, Name: service.Name, FreeCaMode: service.FreeCAMode,
		}
		if service.ServiceType != nil {
			s.ServiceType = new(int(*service.ServiceType))
		}
		result.Services = append(result.Services, s)
	}

	return result, nil
}

func structureNetwork(network *ts.StructureNetwork) *StreamStructureNetwork {
	if network == nil {
		return nil
	}
	result := &StreamStructureNetwork{
		NetworkID: int(network.NetworkID), Name: network.Name,
		TransportStreams: make([]*StreamStructureTransportStream, 0, len(network.TransportStreams)),
	}
	for _, stream := range network.TransportStreams {
		s := &StreamStructureTransportStream{
			TransportStreamID: int(stream.TransportStreamID), OriginalNetworkID: int(stream.OriginalNetworkID),
			SatelliteFrequencyKHz: stream.SatelliteFrequencyKHz, Terrestrial: nil,
			Services: make([]*StreamStructureNITService, 0, len(stream.Services)),
		}
		if t := stream.Terrestrial; t != nil {
			frequencies := make([]float64, 0, len(t.Frequencies))
			for _, f := range t.Frequencies {
				frequencies = append(frequencies, float64(f)/terrestrialFrequencyUnitsPerMHz)
			}
			s.Terrestrial = &StreamStructureTerrestrial{
				AreaCode: int(t.AreaCode), GuardInterval: int(t.GuardInterval), TransmissionMode: int(t.TransmissionMode), FrequenciesMHz: frequencies,
			}
		}
		for _, service := range stream.Services {
			s.Services = append(s.Services, &StreamStructureNITService{ServiceID: int(service.ServiceID), ServiceType: int(service.ServiceType)})
		}
		result.TransportStreams = append(result.TransportStreams, s)
	}

	return result
}

func structureBroadcaster(bit *ts.StructureBIT) *StreamStructureBroadcasterInfo {
	if bit == nil {
		return nil
	}
	result := &StreamStructureBroadcasterInfo{
		OriginalNetworkID: int(bit.OriginalNetworkID), BroadcastViewPropriety: bit.BroadcastViewPropriety,
		SiParameters: structureSIParameters(bit.SIParameters), Broadcasters: make([]*StreamStructureBroadcaster, 0, len(bit.Broadcasters)),
	}
	for _, broadcaster := range bit.Broadcasters {
		result.Broadcasters = append(result.Broadcasters, &StreamStructureBroadcaster{
			BroadcasterID: int(broadcaster.ID), Name: broadcaster.Name, SiParameters: structureSIParameters(broadcaster.SIParameters),
		})
	}

	return result
}

func structureSIParameters(parameters []*ts.StructureSIParameter) []*StreamStructureSIParameter {
	result := make([]*StreamStructureSIParameter, 0, len(parameters))
	for _, parameter := range parameters {
		p := &StreamStructureSIParameter{
			ParameterVersion: int(parameter.ParameterVersion), UpdateTime: parameter.UpdateTime,
			Tables: make([]*StreamStructureSITable, 0, len(parameter.Tables)),
		}
		for _, table := range parameter.Tables {
			p.Tables = append(p.Tables, &StreamStructureSITable{TableID: int(table.TableID), Description: table.Description})
		}
		result = append(result, p)
	}

	return result
}
