import importlib.util
import os
import pathlib
import unittest

spec = importlib.util.spec_from_file_location("handoff", pathlib.Path(__file__).with_name("send-selection.py"))
handoff = importlib.util.module_from_spec(spec)
spec.loader.exec_module(handoff)


class HandoffTest(unittest.TestCase):
    def test_each_argument_is_preserved_without_shell(self):
        app = "/path with spaces/device-share"
        state = "/local state"
        paths = ["file with spaces", "-option", "literal;echo hi"]
        self.assertEqual(
            handoff.command(app, state, paths),
            [app, "--state", state, "--share-selection", "--"] + [os.path.abspath(p) for p in paths],
        )

    def test_reject_bad_invocation(self):
        for app, state, paths in [("relative", None, ["f"]), ("/app", "relative", ["f"]), ("/app", None, []), ("/app", None, ["f"] * 257)]:
            with self.subTest(app=app, state=state, count=len(paths)):
                with self.assertRaises(ValueError):
                    handoff.command(app, state, paths)


if __name__ == "__main__":
    unittest.main()
