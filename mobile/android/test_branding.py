#!/usr/bin/env python3
"""Host-only source checks for app identity and site-consistent Android vectors."""
import unittest
from pathlib import Path
from xml.etree import ElementTree as XML

ANDROID = "{http://schemas.android.com/apk/res/android}"
SVG = "{http://www.w3.org/2000/svg}"
ROOT = Path(__file__).resolve().parents[2]
APP = ROOT / "mobile/android/app"
MAIN = APP / "src/main"
RES = MAIN / "res"
KOTLIN = MAIN / "java/dev/deviceshare/android"


def parse(path):
    return XML.parse(path).getroot()


class BrandingTests(unittest.TestCase):
    def test_manifest_brand_preserves_package_and_launcher(self):
        app = parse(MAIN / "AndroidManifest.xml").find("application")
        self.assertEqual(app.attrib[ANDROID + "label"], "@string/app_name")
        self.assertEqual(app.attrib[ANDROID + "icon"], "@mipmap/ic_medrop_launcher")
        self.assertEqual(app.attrib[ANDROID + "roundIcon"], "@mipmap/ic_medrop_launcher")
        self.assertEqual(app.attrib[ANDROID + "allowBackup"], "false")
        self.assertEqual(app.attrib[ANDROID + "usesCleartextTraffic"], "false")
        launcher = next(a for a in app.findall("activity")
                        if a.attrib[ANDROID + "name"] == ".MainActivity")
        self.assertEqual(launcher.attrib[ANDROID + "exported"], "true")
        self.assertTrue(any(f.find("action").attrib[ANDROID + "name"] == "android.intent.action.MAIN"
                            for f in launcher.findall("intent-filter")))
        tile = next(a for a in app.findall("service")
                    if a.attrib[ANDROID + "name"] == ".TransferTileService")
        self.assertEqual(tile.attrib[ANDROID + "label"], "@string/app_name")
        self.assertEqual(tile.attrib[ANDROID + "icon"], "@drawable/ic_medrop_status")
        self.assertEqual(tile.attrib[ANDROID + "permission"], "android.permission.BIND_QUICK_SETTINGS_TILE")
        gradle = (APP / "build.gradle.kts").read_text()
        self.assertIn('applicationId = "dev.deviceshare.android"', gradle)
        self.assertIn("minSdk = 26", gradle)
        strings = parse(RES / "values/strings.xml")
        self.assertEqual(strings.find("string[@name='app_name']").text, "MeDrop")

    def test_visible_mark_matches_site_geometry_and_palette(self):
        site = parse(ROOT / "site/assets/mark.svg")
        tile = site.find(SVG + "rect")
        glyph = site.find(SVG + "g")
        self.assertEqual((len(glyph.findall(SVG + "rect")), len(glyph.findall(SVG + "path"))), (2, 1))
        background = parse(RES / "values/colors.xml").find("color[@name='medrop_mark_background']")
        self.assertEqual(background.text.lower(), tile.attrib["fill"].lower())
        drawable = parse(RES / "drawable/ic_medrop_mark.xml")
        legacy = parse(RES / "mipmap-anydpi/ic_medrop_launcher.xml")
        self.assertEqual(drawable.attrib[ANDROID + "viewportWidth"], "64")
        self.assertEqual(drawable.attrib[ANDROID + "viewportHeight"], "64")
        paths = drawable.findall("path")
        self.assertEqual([p.attrib for p in paths], [p.attrib for p in legacy.findall("path")])
        self.assertEqual(len(paths), 4)
        self.assertEqual(paths[0].attrib[ANDROID + "fillColor"], "@color/medrop_mark_background")
        self.assertIn("A15,15", paths[0].attrib[ANDROID + "pathData"])
        for bar, vector in zip(glyph.findall(SVG + "rect"), paths[1:3]):
            x, w = float(bar.attrib["x"]), float(bar.attrib["width"])
            self.assertIn(f"M{x + 4:g},15 H{x + w - 4:g}", vector.attrib[ANDROID + "pathData"])
        self.assertTrue(glyph.find(SVG + "path").attrib["d"].startswith("M27.6 15h8.8"))
        self.assertTrue(paths[3].attrib[ANDROID + "pathData"].startswith("M27.6,15 H36.4"))

    def test_adaptive_safe_zone_and_themed_layer(self):
        for api in (26, 33):
            adaptive = parse(RES / f"mipmap-anydpi-v{api}/ic_medrop_launcher.xml")
            self.assertEqual(adaptive.tag, "adaptive-icon")
            self.assertEqual(adaptive.find("background").attrib[ANDROID + "drawable"], "@color/medrop_mark_background")
            self.assertEqual(adaptive.find("foreground").attrib[ANDROID + "drawable"], "@drawable/ic_medrop_foreground")
            if api == 33:
                self.assertEqual(adaptive.find("monochrome").attrib[ANDROID + "drawable"], "@drawable/ic_medrop_monochrome")
            else:
                self.assertIsNone(adaptive.find("monochrome"))
        fore = parse(RES / "drawable/ic_medrop_foreground.xml")
        mono = parse(RES / "drawable/ic_medrop_monochrome.xml")
        mark = parse(RES / "drawable/ic_medrop_mark.xml")
        group, mono_group = fore.find("group"), mono.find("group")
        self.assertEqual(group.attrib, mono_group.attrib)
        self.assertEqual(fore.attrib[ANDROID + "viewportWidth"], "108")
        self.assertEqual(fore.attrib[ANDROID + "viewportHeight"], "108")
        scale = float(group.attrib[ANDROID + "scaleX"])
        self.assertEqual(scale, float(group.attrib[ANDROID + "scaleY"]))
        self.assertAlmostEqual(32 * scale + float(group.attrib[ANDROID + "translateX"]), 54)
        self.assertAlmostEqual(32 * scale + float(group.attrib[ANDROID + "translateY"]), 54)
        self.assertLess((21 ** 2 + 17 ** 2) ** .5 * scale, 33)  # glyph corners within adaptive 66dp safe zone
        for base, color, monochrome in zip(mark.findall("path")[1:], group.findall("path"), mono_group.findall("path")):
            self.assertEqual(base.attrib, color.attrib)
            self.assertEqual(color.attrib[ANDROID + "pathData"], monochrome.attrib[ANDROID + "pathData"])
            self.assertEqual(monochrome.attrib[ANDROID + "fillColor"], "#FFFFFFFF")

    def test_header_and_status_use_brand_resources_without_identity_migration(self):
        design = (KOTLIN / "ShareDesign.kt").read_text()
        self.assertIn("painterResource(R.drawable.ic_medrop_mark)", design)
        self.assertIn("stringResource(R.string.app_name)", design)
        self.assertNotIn('"DEVICE SHARE"', design)
        service = (KOTLIN / "TransferService.kt").read_text()
        self.assertIn(".setSmallIcon(R.drawable.ic_medrop_status)", service)
        self.assertIn("R.string.transfer_notification_title", service)
        self.assertIn('"dev.deviceshare.android.START"', service)
        self.assertIn('"file-transfer"', service)
        settings = (KOTLIN / "AppSettings.kt").read_text()
        self.assertIn('"device-share-settings"', settings)
        lan = (KOTLIN / "LanDiscovery.kt").read_text()
        self.assertIn('"_deviceshare._tcp."', lan)
        self.assertIn('.ifBlank { "MeDrop" }', lan)
        status = parse(RES / "drawable/ic_medrop_status.xml")
        self.assertEqual(status.attrib[ANDROID + "width"], "24dp")
        self.assertTrue(all(p.attrib[ANDROID + "fillColor"] == "#FFFFFFFF"
                            for p in status.findall("path")))


if __name__ == "__main__":
    unittest.main(verbosity=2)
