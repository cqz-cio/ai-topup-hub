# 幸运木 Windows 监测程序巡检

新加坡的 `cardnet-xrwatch.timer` 每 30 秒运行一次 `watch.py tick`。这里保存 2026-12-15 核对过的服务端脚本和 systemd 单元。文件均已按原始 SHA-256 核对。代码库不包含 Windows 客户端、上报入口配置、签名密钥、样本、运行状态或邮件凭据。

## 信号的含义

Windows 端报告进程数量、安装路径及窗口响应。新加坡的入口写入带接收时间的样本，脚本读取当前日志及上一份轮转日志各自末尾最多 32 KiB，检查 HMAC、发送时间及顺序。连续异常触发告警，210 秒没有有效报告算失联。告警与恢复通知依赖原有的启用标记和邮件设置。正常巡检报告安排在北京时间 9 点与 21 点。

`OK` 仅说明接收到了正常的进程巡检报告。支付宝登录状态、收款码、实际到账、订单匹配和发货结果要分别核对。巡检程序不提交订单、不主动查单、不写业务库。它会更新自己的本地状态，具备发送运维邮件的能力。日常核对无需运行 `test` 或手动触发 `tick`。

## 只读核对

```sh
systemctl show cardnet-xrwatch.timer -p ActiveState -p LastTriggerUSec
systemctl show cardnet-xrwatch.service -p Result -p ExecMainStatus
stat -c '%U %G %a' /var/lib/cardnet-xrwatch /var/lib/cardnet-xrwatch/state.json
sha256sum /opt/cardnet-xrwatch/watch.py /etc/systemd/system/cardnet-xrwatch.{service,timer}
```

商城启用 `order.xrpay_watch_enabled` 后，只读取本机 `/var/lib/cardnet-xrwatch/state.json`。部署时确认服务用户可以读取该文件。沿用现有私有权限，避免开放给其他用户。商城不需要巡检签名密钥。巡检脚本依赖 systemd 的 `LoadCredential` 及已有的样本写入端，只复制脚本无法从零搭建 Windows 上报链路。

## 离线测试

从仓库根目录运行以下命令。测试使用一次性随机密钥、合成样本和模拟邮件回执，日志中的 `smtp-accepted` 由模拟发送函数触发。

```sh
python3 -B -m unittest discover -s ops/xrpay-watch -p 'test_*.py'
```

关于订单查证、同额保护与可选开关，见[支付接入说明](../../docs/xrpay-alipay.md)。
