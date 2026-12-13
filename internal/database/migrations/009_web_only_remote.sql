-- M17：SSH/VNC/RDP 统一仅 Web 入口；公网 TCP 只能通过 TCP 类型映射提供。

UPDATE mappings
SET tcp_mode = 'none', tcp_port = NULL
WHERE protocol IN ('ssh', 'vnc', 'rdp') AND tcp_mode <> 'none';
