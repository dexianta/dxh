package tui

import (
	"fmt"
	"strconv"

	"github.com/charmbracelet/lipgloss"
)

// pixelMat is what a dot is made of; the palette turns (material, time of day) into colour.
type pixelMat uint8

const (
	matNone    pixelMat = iota
	matHero             // the vehicle: harness accent colour
	matScarf            // the runner's scarf
	matSail             // canvas sails
	matSunHigh          // day sun / top of the sunset
	matSunMid           // sunset middle stripes
	matSunLow           // sunset lowest stripes
	matMoon
	matStar
	matCloud
	matHill
	matMountain
	matIsland
	matTree
	matBush
	matGrass
	matSoil
	matRoad
	matRoadPaint
	matWater
	matWaterDeep
	matGlint // the sun's reflection on water
	matRail
	matSleeper
	matBallast
	matWood
	matWire
	matRock
	matStone
	matLamp
	matBeam
	matSpark
	matSmoke
	matContrail
	matReflection
	matDolphin
	matGull
	matBrick
	matIron
	matCity
	matCrate
	matFields
	matFlash
	matWarpFar       // distant stars
	matWarpMid       // stars on approach
	matWarpNear      // stars streaking past
	matEuropaGrid    // blueprint grid
	matEuropaDust    // star dust
	matEuropaLine    // recent trajectory loops
	matEuropaLineOld // older loops, Europa's orbit ring
	matEuropaMoon
	matJupiter
	matJupiterBand
	matDiskHot   // accretion disk, inner edge
	matDiskWarm  // accretion disk, middle
	matDiskCool  // accretion disk, outer reaches
	matJet       // polar jets
	matDiskEmber // accretion disk, faint outer glow
	matDiscoPink
	matDiscoCyan
	matDiscoYellow
	matDiscoGreen
	matDiscoPurple
	matDiscoOrange
	matDiscoFloor // unlit LED tiles
	matBallSilver // mirror-ball silver
	matWarpStrip  // hyperspace tunnel strips
	matNeonGrid
	matNeonGridFar
	matNeonSunTop
	matNeonSunMid
	matNeonSunLow
	matNeonMountain
	matRain
	matRainFar
	matSplash
	matLightning
	matCurrentA
	matCurrentB
	matCurrentC
	matAuroraGreen
	matAuroraTeal
	matAuroraViolet
	matAuroraPink
	matFirefly
	matFireflyHalo
	matSnow
	matSnowFar
	matSnowPile
	matRadar
	matRadarDim
	matRadarAlert
	matRadarRing
	matLifeBorn
	matLifeYoung
	matLifeOld
	matGalaxyCore
	matGalaxyArm
	matGalaxyDust
	matGalaxyNebula
	matCount
)

type pixelPeriod int

const (
	periodDay pixelPeriod = iota
	periodDusk
	periodNight
)

// pixelPaletteDark is the colour script for dark terminals: day / dusk / night. Scenery
// stays soft and slightly desaturated so the hero (harness colour) and the lights pop;
// dusk leans lavender and coral, night leans slate blue.
var pixelPaletteDark = [matCount][3]string{
	matScarf:         {"#FF6B6B", "#FF7A85", "#D9576A"},
	matSail:          {"#F2F4F8", "#FBE3DA", "#B9C3D6"},
	matSunHigh:       {"#F7D774", "#FFD580", "#E8E3C9"},
	matSunMid:        {"#F7C75E", "#FF9E64", "#E8E3C9"},
	matSunLow:        {"#F2B45A", "#F7768E", "#E8E3C9"},
	matMoon:          {"#E8E3C9", "#F1E6C8", "#EEE7CB"},
	matStar:          {"#8FA3C7", "#B7A6D6", "#9DB0D6"},
	matCloud:         {"#AEB9C7", "#D7A1B4", "#4C5874"},
	matHill:          {"#5F8F68", "#7D6A9E", "#34405C"},
	matMountain:      {"#6C7FA3", "#8A6F9E", "#3A4663"},
	matIsland:        {"#5C7A86", "#7A6890", "#33405A"},
	matTree:          {"#4FA36B", "#5F8A5E", "#2F5546"},
	matBush:          {"#6FB37A", "#6E8A5E", "#2F5546"},
	matGrass:         {"#7CC46B", "#8AAE62", "#3E6B4A"},
	matSoil:          {"#7A5C45", "#6B4E44", "#3D3340"},
	matRoad:          {"#9AA3AD", "#8E8A99", "#5A6273"},
	matRoadPaint:     {"#E8C468", "#E8B068", "#9C8A5A"},
	matWater:         {"#5AB0E0", "#6C8FD0", "#3D5A8C"},
	matWaterDeep:     {"#3A6F9A", "#4A5E94", "#273C63"},
	matGlint:         {"#FFE29A", "#FFB86C", "#C9C3A8"},
	matRail:          {"#A7B1BF", "#A59DB3", "#6C7690"},
	matSleeper:       {"#8A6A4C", "#7D5F51", "#4A3B38"},
	matBallast:       {"#6B6F78", "#625C6C", "#3A3F4C"},
	matWood:          {"#A07850", "#8F6A55", "#5A4636"},
	matWire:          {"#6B7480", "#6E6478", "#3F4658"},
	matRock:          {"#8C939C", "#857D91", "#4F5566"},
	matStone:         {"#E6E6E6", "#E2C9C9", "#8A93A6"},
	matLamp:          {"#FFD479", "#FFCB6B", "#FFE08A"},
	matBeam:          {"#C9B47A", "#D8A878", "#A89A6A"},
	matSpark:         {"#FFD866", "#FFC966", "#FFE08A"},
	matSmoke:         {"#B8C0CC", "#C7B3C7", "#6A7387"},
	matContrail:      {"#DCE3EA", "#F0C9D2", "#7B869C"},
	matReflection:    {"#4E8FBF", "#7E78B8", "#36507F"},
	matDolphin:       {"#8EC7E8", "#A9B8E8", "#6F8FC0"},
	matGull:          {"#E6EAF0", "#F2D7DE", "#9AA6BC"},
	matBrick:         {"#C0634A", "#B25E5E", "#6E3E3E"},
	matIron:          {"#8D96A3", "#8B87A0", "#555D70"},
	matCity:          {"#4E5A6E", "#6B5878", "#2E3850"},
	matCrate:         {"#C8A165", "#C49470", "#7D6650"},
	matFields:        {"#6FA86A", "#8A8A6A", "#36513F"},
	matFlash:         {"#FFFFFF", "#FFF4E0", "#FFFFFF"},
	matWarpFar:       {"#4A5A7A", "#4A5A7A", "#4A5A7A"},
	matWarpMid:       {"#9DB4E0", "#9DB4E0", "#9DB4E0"},
	matWarpNear:      {"#E8F0FF", "#E8F0FF", "#E8F0FF"},
	matDiskHot:       {"#FFF3D6", "#FFF3D6", "#FFF3D6"},
	matDiskWarm:      {"#FFB25C", "#FFB25C", "#FFB25C"},
	matDiskCool:      {"#D9506E", "#D9506E", "#D9506E"},
	matJet:           {"#A8DCFF", "#A8DCFF", "#A8DCFF"},
	matDiskEmber:     {"#7A2E4A", "#7A2E4A", "#7A2E4A"},
	matDiscoPink:     {"#FF5FD2", "#FF5FD2", "#FF5FD2"},
	matDiscoCyan:     {"#3FE3FF", "#3FE3FF", "#3FE3FF"},
	matDiscoYellow:   {"#FFE14D", "#FFE14D", "#FFE14D"},
	matDiscoGreen:    {"#5CFF9A", "#5CFF9A", "#5CFF9A"},
	matDiscoPurple:   {"#A77BFF", "#A77BFF", "#A77BFF"},
	matDiscoOrange:   {"#FF9A3D", "#FF9A3D", "#FF9A3D"},
	matDiscoFloor:    {"#3A2E55", "#3A2E55", "#3A2E55"},
	matBallSilver:    {"#C9CED8", "#C9CED8", "#C9CED8"},
	matWarpStrip:     {"#7FE3FF", "#7FE3FF", "#7FE3FF"},
	matEuropaGrid:    {"#26303C", "#26303C", "#26303C"},
	matEuropaDust:    {"#3A4658", "#3A4658", "#3A4658"},
	matEuropaLine:    {"#D6DEEA", "#D6DEEA", "#D6DEEA"},
	matEuropaLineOld: {"#6E7A8E", "#6E7A8E", "#6E7A8E"},
	matEuropaMoon:    {"#EFE6D2", "#EFE6D2", "#EFE6D2"},
	matJupiter:       {"#E2C9A0", "#E2C9A0", "#E2C9A0"},
	matJupiterBand:   {"#B88E62", "#B88E62", "#B88E62"},
	matNeonGrid:      {"#FF4FD8", "#FF4FD8", "#FF4FD8"},
	matNeonGridFar:   {"#7A3FB8", "#7A3FB8", "#7A3FB8"},
	matNeonSunTop:    {"#FFE14D", "#FFE14D", "#FFE14D"},
	matNeonSunMid:    {"#FF8C42", "#FF8C42", "#FF8C42"},
	matNeonSunLow:    {"#FF3E8A", "#FF3E8A", "#FF3E8A"},
	matNeonMountain:  {"#3FC8FF", "#3FC8FF", "#3FC8FF"},
	matRain:          {"#8FB2E0", "#8FB2E0", "#8FB2E0"},
	matRainFar:       {"#4A6488", "#4A6488", "#4A6488"},
	matSplash:        {"#C8DCF5", "#C8DCF5", "#C8DCF5"},
	matLightning:     {"#F2EEFF", "#F2EEFF", "#F2EEFF"},
	matCurrentA:      {"#3FE0C8", "#3FE0C8", "#3FE0C8"},
	matCurrentB:      {"#5FA8FF", "#5FA8FF", "#5FA8FF"},
	matCurrentC:      {"#A77BFF", "#A77BFF", "#A77BFF"},
	matAuroraGreen:   {"#5CFF9A", "#5CFF9A", "#5CFF9A"},
	matAuroraTeal:    {"#3FD8D0", "#3FD8D0", "#3FD8D0"},
	matAuroraViolet:  {"#9D6BFF", "#9D6BFF", "#9D6BFF"},
	matAuroraPink:    {"#FF6FB5", "#FF6FB5", "#FF6FB5"},
	matFirefly:       {"#EAFF6A", "#EAFF6A", "#EAFF6A"},
	matFireflyHalo:   {"#7F9A3A", "#7F9A3A", "#7F9A3A"},
	matSnow:          {"#F0F5FF", "#F0F5FF", "#F0F5FF"},
	matSnowFar:       {"#8A9AB5", "#8A9AB5", "#8A9AB5"},
	matSnowPile:      {"#D8E4F5", "#D8E4F5", "#D8E4F5"},
	matRadar:         {"#5CFF8A", "#5CFF8A", "#5CFF8A"},
	matRadarDim:      {"#2F7A4A", "#2F7A4A", "#2F7A4A"},
	matRadarAlert:    {"#FFB347", "#FFB347", "#FFB347"},
	matRadarRing:     {"#24543A", "#24543A", "#24543A"},
	matLifeBorn:      {"#E8FBFF", "#E8FBFF", "#E8FBFF"},
	matLifeYoung:     {"#7FE3FF", "#7FE3FF", "#7FE3FF"},
	matLifeOld:       {"#5C6FB8", "#5C6FB8", "#5C6FB8"},
	matGalaxyCore:    {"#FFE9B0", "#FFE9B0", "#FFE9B0"},
	matGalaxyArm:     {"#A9C4FF", "#A9C4FF", "#A9C4FF"},
	matGalaxyDust:    {"#4A5A8A", "#4A5A8A", "#4A5A8A"},
	matGalaxyNebula:  {"#FF7AB8", "#FF7AB8", "#FF7AB8"},
}

func (p *pixelWorld) period() pixelPeriod {
	switch {
	case p.night():
		return periodNight
	case p.lowSun():
		return periodDusk
	default:
		return periodDay
	}
}

// colorPalette colours a canvas by material for the given time of day. On light themes every
// swatch is darkened so it keeps contrast against a pale background.
func colorPalette(hero lipgloss.AdaptiveColor, period pixelPeriod) func(uint8, pixelMat) lipgloss.TerminalColor {
	cache := map[pixelMat]lipgloss.TerminalColor{}
	return func(ink uint8, mat pixelMat) lipgloss.TerminalColor {
		if mat == matHero || mat == matNone || int(mat) >= int(matCount) {
			return inkColor(ink, hero)
		}
		if c, ok := cache[mat]; ok {
			return c
		}
		dark := pixelPaletteDark[mat][period]
		if dark == "" {
			return inkColor(ink, hero)
		}
		c := lipgloss.AdaptiveColor{Light: shadeHex(dark, 0.62), Dark: dark}
		cache[mat] = c
		return c
	}
}

// shadeHex scales a #RRGGBB colour's channels by f (f < 1 darkens).
func shadeHex(hex string, f float64) string {
	if len(hex) != 7 || hex[0] != '#' {
		return hex
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return hex
	}
	ch := func(shift uint) int {
		c := float64((v>>shift)&0xFF) * f
		if c > 255 {
			c = 255
		}
		return int(c + 0.5)
	}
	return fmt.Sprintf("#%02X%02X%02X", ch(16), ch(8), ch(0))
}
