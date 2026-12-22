import unittest
import json
import subprocess
from pathlib import Path
from unittest.mock import Mock

from linux import WindowLauncher, TrayControl, decode_status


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

    def test_open_inbox_is_literal_and_never_quick(self):
        spawn = Mock(return_value=Mock())
        launcher = WindowLauncher("/desktop", spawn=spawn)
        launcher.launch(inbox=True)
        spawn.assert_called_once_with(["/desktop", "--open-inbox"], start_new_session=True)
        with self.assertRaises(ValueError):
            launcher.launch(quick=True, inbox=True)


class TrayControlTest(unittest.TestCase):
    def setUp(self):
        self.target = {"display_peer": '"lab"', "fingerprint": "b"*64, "revision": "a"*64}
        self.snapshot = {"daemon_online": True, "transfers": {"active": 1, "queued": 2, "paused": 0, "recent_finished": 3},
                         "pending_incoming": 1, "pause_target": self.target}
        self.base = ["/trusted desktop", "--state", "/local state"]

    def test_status_and_pause_use_exact_arguments_and_receipt(self):
        run = Mock(side_effect=[subprocess.CompletedProcess([], 0, json.dumps(self.snapshot).encode()),
                                subprocess.CompletedProcess([], 0, b'{"state":"paused"}')])
        control = TrayControl(self.base, run=run)
        self.assertEqual(control.status(), self.snapshot)
        control.pause(self.snapshot)
        self.assertEqual(run.call_args_list[0].args[0], self.base + ["--tray-status"])
        self.assertEqual(run.call_args_list[1].args[0], self.base + ["--tray-pause", "--tray-pin", "b"*64, "--tray-revision", "a"*64])
        self.assertTrue(all("shell" not in call.kwargs for call in run.call_args_list))

    def test_invalid_status_and_uncertain_receipt_are_rejected(self):
        for data in [
            b'{"daemon_online":false,"pending_incoming":1}',
            b'{"daemon_online":"yes"}',
            b'{"daemon_online":true,"transfers":{"active":true,"queued":0,"paused":0,"recent_finished":0}}',
            json.dumps({"daemon_online":True,"pause_target":{**self.target,"revision":"not-a-digest"}}).encode()
        ]:
            with self.assertRaises(ValueError):
                decode_status(data)
        run = Mock(return_value=subprocess.CompletedProcess([], 0, b'{"state":"paused","extra":true}'))
        control = TrayControl(self.base, run=run)
        with self.assertRaises(RuntimeError):
            control.pause(self.snapshot)
        with self.assertRaises(ValueError):
            control.pause({"daemon_online":False})
        self.assertEqual(run.call_count, 1)


if __name__ == "__main__":
    unittest.main()
