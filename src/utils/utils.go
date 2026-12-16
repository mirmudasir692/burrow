package utils

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"strings"
)

func deviceID() (string, error) {
	mac, err := firstMAC()
	if err != nil {
		host, herr := hostname()
		if herr != nil {
			return "", fmt.Errorf("no MAC and no hostname: %v / %v", err, herr)
		}
		mac = "host:" + host
	}
	sum := sha256.Sum256([]byte(mac))
	return hex.EncodeToString(sum[:6]), nil // 6 bytes -> 12 hex chars
}
func wordsFromID(id string) string {
	sum := sha256.Sum256([]byte(id))
	n1 := binary.BigEndian.Uint16(sum[0:2])
	n2 := binary.BigEndian.Uint16(sum[2:4])
	n3 := binary.BigEndian.Uint16(sum[4:6])
	w1 := WORD_LIST[int(n1)%len(WORD_LIST)]
	w2 := WORD_LIST[int(n2)%len(WORD_LIST)]
	w3 := WORD_LIST[int(n3)%len(WORD_LIST)]
	return strings.Join([]string{w1, w2, w3}, "-")
}

func GenerateURL() (string, error) {
	h, err := GenerateHost(BASE_SUBDOMAIN)
	if err != nil {
		return "", err
	}
	return "http://" + h, nil
}
func firstMAC() (string, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(iface.HardwareAddr) == 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		if strings.HasPrefix(name, "docker") ||
			strings.HasPrefix(name, "veth") ||
			strings.HasPrefix(name, "br-") ||
			strings.HasPrefix(name, "virbr") ||
			strings.HasPrefix(name, "vmnet") {
			continue
		}
		return iface.HardwareAddr.String(), nil
	}
	return "", fmt.Errorf("no non-loopback MAC found")
}

func hostname() (string, error) {
	h, err := os.Hostname()
	if err != nil {
		return "", err
	}
	return strings.ToLower(h), nil
}
func GenerateHost(baseHost string) (string, error) {
	id, err := deviceID()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s.%s", wordsFromID(id), baseHost), nil
}
func GenerateSubdomain() (string, error) {
	id, err := deviceID()
	if err != nil {
		return "", err
	}
	return wordsFromID(id), nil
}
func BindPortWithUrl(port int, url string) {
	POST_ALIAS[url] = fmt.Sprintf("%d", port)
	fmt.Println(POST_ALIAS)
}
func UnbindPortWithUrl() {
	POST_ALIAS = make(map[string]string)
}
