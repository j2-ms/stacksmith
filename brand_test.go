package stacksmith

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"
)

func TestPortainerLogoFramesOneCopyOfTheOriginalArtwork(t *testing.T) {
	type view struct {
		ID     string `xml:"id,attr"`
		Bounds string `xml:"viewBox,attr"`
		Use    []struct {
			Href string `xml:"href,attr"`
			X    string `xml:"x,attr"`
			Y    string `xml:"y,attr"`
		} `xml:"use"`
		Tile []struct {
			Fill string `xml:"fill,attr"`
		} `xml:"rect"`
		Extra []struct{ XMLName xml.Name } `xml:",any"`
	}
	var logo struct {
		Defs struct {
			ID     string `xml:"id,attr"`
			Source []byte `xml:",innerxml"`
		} `xml:"defs>g"`
		Style   string                       `xml:"style"`
		Bounds  string                       `xml:"viewBox,attr"`
		Sidebar view                         `xml:"svg"`
		Login   view                         `xml:"g"`
		Extra   []struct{ XMLName xml.Name } `xml:",any"`
	}
	if err := xml.Unmarshal(PortainerLogo(), &logo); err != nil {
		t.Fatal(err)
	}
	if logo.Defs.ID != "art" || !bytes.Equal(logo.Defs.Source, []byte(lockup)) ||
		len(logo.Extra) != 0 {
		t.Fatal("expected two views of the unmodified source")
	}
	const switchViews = `#sidebar { display: none }
@media (max-width: 220px) {
  #signin { display: none }
  #sidebar { display: inline }
}`
	if strings.TrimSpace(logo.Style) != switchViews {
		t.Fatal("only the sign-in tile should be visible above 220px and only the sidebar below or at 220px")
	}
	side, login := logo.Sidebar, logo.Login
	if side.ID != "sidebar" || side.Bounds != "5 13 299.63 38" ||
		len(side.Use) != 1 || side.Use[0].Href != "#art" || side.Use[0].X != "" || side.Use[0].Y != "" ||
		len(side.Tile) != 0 || len(side.Extra) != 0 {
		t.Fatal("the sidebar needs the exact unpadded path bounds on a transparent surface")
	}
	if login.ID != "signin" || logo.Bounds != "0 0 341 121" ||
		len(login.Use) != 1 || login.Use[0].Href != "#art" || login.Use[0].X != "15" || login.Use[0].Y != "28" ||
		len(login.Tile) != 1 || login.Tile[0].Fill != "#16191F" || len(login.Extra) != 0 {
		t.Fatal("sign-in needs the original dark tile in both themes")
	}
}
