import importlib.util
from pathlib import Path
import unittest


spec = importlib.util.spec_from_file_location("webhook_validation", Path(__file__).with_name("validate.py"))
validator = importlib.util.module_from_spec(spec)
spec.loader.exec_module(validator)


class TerminalTextTests(unittest.TestCase):
    def test_guided_name_requires_its_word_separator(self):
        for name, matches in (
            ("Response notifications", True),
            ("Response\nnotifications", True),
            ("Response \n  notifications", True),
            ("Responsenotifications", False),
            ("Response  notifications", False),
            ("Respon\nse notifications", False),
        ):
            with self.subTest(name=name):
                found = validator.contains_terminal_text("Name: " + name, "Response notifications", 40)
                self.assertEqual(found, matches)

    def test_command_survives_hard_wraps_at_both_widths(self):
        command = ("After fixing the receiver, retry: openai webhooks test "
                   "'--webhook-endpoint-id=wh_demo' '--event-type=response.completed'")
        for width in (40, 80):
            with self.subTest(width=width):
                wrapped = "\n".join(command[i:i + width] for i in range(0, len(command), width))
                self.assertTrue(validator.contains_terminal_text(wrapped, command, width))
                merged = command.replace("fixing the", "fixingthe")
                self.assertFalse(validator.contains_terminal_text(wrapped, merged, width))

    def test_word_wrap_at_terminal_edge_preserves_expected_space(self):
        transcript = "Response".rjust(40) + "\nnotifications"
        self.assertTrue(validator.contains_terminal_text(transcript, "Response notifications", 40))


if __name__ == "__main__":
    unittest.main()
