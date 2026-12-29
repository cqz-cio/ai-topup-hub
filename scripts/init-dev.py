"""从已跟踪的模板生成一份仅限本机使用的开发配置。只用 Python 标准库。"""
import base64
import json
import os
from pathlib import Path
import re
import secrets

ROOT = Path(__file__).resolve().parents[1]


def render(template):
    # 只替换模板中明确列出的标量。模板结构发生变化时停止，避免使用默认密钥。
    values = {
        "app.secret_key": secrets.token_hex(32),
        "jwt.secret": secrets.token_hex(32),
        "user_jwt.secret": secrets.token_hex(32),
        "security.verification_hmac_key": base64.b64encode(secrets.token_bytes(32)).decode(),
        "server.host": "127.0.0.1",
        "database.driver": "sqlite",
        "database.dsn": "./db/dujiao.dev.db",
        "bootstrap.default_admin_username": "local_admin",
        "bootstrap.default_admin_password": secrets.token_hex(16) + "Aa9!",
        "redis.enabled": False,
        "queue.enabled": False,
        "email.enabled": False,
    }
    section = ""
    output = []
    seen = set()
    for line in template.splitlines():
        heading = re.match(r"^(\w+):", line)
        if heading:
            section = heading[1]
        field = re.match(r"^  (\w+):", line)
        if field:
            key = section + "." + field[1]
            if key in values:
                if key in seen:
                    raise ValueError("模板字段重复 " + key)
                seen.add(key)
                line = field[0] + " " + json.dumps(values[key])
        output.append(line)
    if seen != values.keys():
        raise ValueError("配置模板缺少字段 " + ", ".join(sorted(values.keys() - seen)))
    return "\n".join(output) + "\n"


def main():
    target = ROOT / "config.yml"
    if target.exists():
        print("保留已有 config.yml，未做更改。")
        return
    if (ROOT / "db" / "dujiao.dev.db").exists() or (ROOT / "config.yaml").exists():
        raise SystemExit("检测到旧开发库或 config.yaml，请保留原密钥，在全新检出目录初始化。")
    data = render((ROOT / "config.yml.example").read_text(encoding="utf-8-sig"))
    fd = os.open(target, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as file:
        file.write(data)
    print("已创建本机 config.yml。启动前确认环境变量未指向外部服务。")
    print("开发管理员为 local_admin，随机密码仅保存在本机配置的 bootstrap 段。")


if __name__ == "__main__":
    main()
