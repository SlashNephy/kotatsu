package ts

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

// sectionOfSize は、section_length まで含めた大きさが size のセクションを作る。
func sectionOfSize(size int) []byte {
	section := bytes.Repeat([]byte{0x01}, size)
	length := size - 3
	section[1], section[2] = 0xF0|byte(length>>8&0x0F), byte(length&0xFF)

	return section
}

// packetPayloads は、sections を続けて並べ、パケットのペイロードに分ける。最後のパケットの余りは 0xFF で埋める。
func packetPayloads(sections ...[]byte) [][]byte {
	data := append([]byte{0}, bytes.Join(sections, nil)...)
	payloads := [][]byte{}
	for len(data) > 0 {
		payload := bytes.Repeat([]byte{stuffingByte}, PacketSize-4)
		data = data[copy(payload, data):]
		payloads = append(payloads, payload)
	}

	return payloads
}

// TestSectionAssemblerSizes は、上限までの大きさのセクションを、後ろの埋めるバイトや次のセクションが続いても組み立てることを確認する。
func TestSectionAssemblerSizes(t *testing.T) {
	t.Parallel()

	small := sectionOfSize(20)
	tests := []struct {
		name     string
		sections [][]byte
		want     [][]byte
	}{
		{name: "one packet", sections: [][]byte{small}, want: [][]byte{small}},
		{name: "several packets", sections: [][]byte{sectionOfSize(1024)}, want: [][]byte{sectionOfSize(1024)}},
		{name: "largest", sections: [][]byte{sectionOfSize(maxSectionSize)}, want: [][]byte{sectionOfSize(maxSectionSize)}},
		{
			name:     "largest followed by another in the same packet",
			sections: [][]byte{sectionOfSize(maxSectionSize), small},
			want:     [][]byte{sectionOfSize(maxSectionSize), small},
		},
		{name: "over the limit", sections: [][]byte{sectionOfSize(maxSectionSize + 1)}, want: [][]byte{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := [][]byte{}
			assembler := newSectionAssembler()
			for i, payload := range packetPayloads(tt.sections...) {
				assembler.feed(i == 0, payload, func(section []byte) {
					got = append(got, bytes.Clone(section))
				})
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
