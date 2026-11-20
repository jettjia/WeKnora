package license

import (
	"errors"
	"os"
	"strings"
)

// 机器指纹来源：宿主机 /etc/machine-id（Ubuntu 自带），回退 dbus 路径。
// 容器内需在 compose 里只读挂载宿主机文件，否则读到的可能为空——为空时
// 服务层判定 StatusMachineUnknown 并保持锁死，同时启动日志会明确警告。
var machineIDPaths = []string{"/etc/machine-id", "/var/lib/dbus/machine-id"}

// MachineID 读取宿主机 machine-id 原文（trim 后）。
// 一个部署只有一个指纹；读不到返回错误（调用方判锁，不做任何回退猜测——
// 指纹关系到授权绑定，宁锁勿猜）。
func MachineID() (string, error) {
	for _, path := range machineIDPaths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		id := strings.TrimSpace(string(raw))
		if id != "" {
			return id, nil
		}
	}
	return "", errors.New("license: machine-id not readable from " + strings.Join(machineIDPaths, ", "))
}

// MachineIDHash 当前机器的指纹（HashMachineID(MachineID())）。
func MachineIDHash() (string, error) {
	id, err := MachineID()
	if err != nil {
		return "", err
	}
	return HashMachineID(id), nil
}
