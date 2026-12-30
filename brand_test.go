package stacksmith

import (
	"bytes"
	"encoding/xml"
	"testing"
)

func TestPortainerLogoKeepsOnlyTheOriginalArtwork(t *testing.T) {
	var wrapper struct {
		ViewBox string `xml:"viewBox,attr"`
		Style   string `xml:"style"`
		Group   struct {
			Transform string `xml:"transform,attr"`
			Art       []byte `xml:",innerxml"`
		} `xml:"g"`
		Extra []struct{ XMLName xml.Name } `xml:",any"`
	}
	if err := xml.Unmarshal(PortainerLogo(), &wrapper); err != nil {
		t.Fatal(err)
	}
	// The 341 × 121 canvas scales uniformly to 155 × 55. Center the
	// 310.7 × 64 source with clear space and no background or frame.
	if wrapper.ViewBox != "0 0 341 121" || wrapper.Group.Transform != "translate(15 28)" ||
		len(wrapper.Extra) != 0 || !bytes.Equal(wrapper.Group.Art, []byte(lockup)) {
		t.Fatal("expected the unmodified transparent lockup on a proportional canvas")
	}
	if wrapper.Style == "" {
		t.Fatal("the pale sidebar artwork needs contrast on light sign-in pages")
	}
}
