import sys
import time

import pyatspi


def find_control(node, role, name):
    if node.getRole() == role and node.name == name:
        return node
    for child in node:
        control = find_control(child, role, name)
        if control is not None:
            return control
    return None


def wait_for(check, description, seconds):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        result = check()
        if result:
            return result
        time.sleep(0.1)
    raise SystemExit(f"SMOKE: timed out waiting for {description}")


def click(button):
    if not button.queryAction().doAction(0):
        raise SystemExit(f"SMOKE: could not press {button.name!r}")


def main(pid):
    desktop = pyatspi.Registry.getDesktop(0)

    def control(role, name):
        for app in desktop:
            if app.get_process_id() == pid:
                return find_control(app, role, name)
        return None

    password = "linux-smoke-test"
    for name in ("主密码", "确认主密码"):
        field = wait_for(
            lambda: control(pyatspi.ROLE_PASSWORD_TEXT, name),
            repr(name),
            15,
        )
        if not field.queryEditableText().setTextContents(password):
            raise SystemExit(f"SMOKE: could not enter text in {name!r}")

    setup = wait_for(
        lambda: control(pyatspi.ROLE_PUSH_BUTTON, "创建保险库"),
        "vault setup button",
        5,
    )
    click(setup)
    menu_role = getattr(pyatspi, "ROLE_PUSH_BUTTON_MENU", pyatspi.ROLE_PUSH_BUTTON)
    new_session = wait_for(
        lambda: control(menu_role, "新建"),
        "new session menu after vault setup",
        15,
    )
    print("SMOKE: initialized and opened the test vault", flush=True)
    click(new_session)
    terminal = wait_for(
        lambda: control(pyatspi.ROLE_MENU_ITEM, "新建本地终端"),
        "new local terminal menu item",
        5,
    )
    click(terminal)


if __name__ == "__main__":
    main(int(sys.argv[1]))
