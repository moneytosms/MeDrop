import unittest
from pathlib import Path
from unittest.mock import Mock

from linux import WindowLauncher


class WindowLauncherTest(unittest.TestCase):
    def test_arguments_are_literal_and_state_is_explicit(self):
        child = Mock()
        spawn = Mock(return_value=child)
        launcher = WindowLauncher("/synthetic path/window", Path("/state folder"), spawn)
        launcher.launch(True)
        spawn.assert_called_once_with(
            ["/synthetic path/window", "--state", "/state folder", "--quick-share"],
            start_new_session=True,
        )

    def test_concurrent_window_cap_and_reaping(self):
        children = [Mock() for _ in range(5)]
        for child in children:
            child.poll.return_value = None
        spawn = Mock(side_effect=children)
        launcher = WindowLauncher("/synthetic/window", spawn=spawn)
        for _ in range(4):
            launcher.launch(False)
        with self.assertRaisesRegex(RuntimeError, "Close a sharing window"):
            launcher.launch(False)
        self.assertEqual(spawn.call_count, 4)
        children[0].poll.return_value = 0
        launcher.launch(False)
        self.assertEqual(spawn.call_count, 5)
        spawn.assert_called_with(["/synthetic/window"], start_new_session=True)


if __name__ == "__main__":
    unittest.main()
