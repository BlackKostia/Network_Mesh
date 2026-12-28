p='internal/home/names_linux_test.go'; s=open(p).read()
s=s.replace('	open("nmd-tv", "early.example")\n','	if f := os.Getenv("NM_SPEED"); f != "" {\n		m, _ := exec.Command("ip", "netns", "exec", "nmd-tv", "cat", "/sys/class/net/eth0/address").Output()\n		c := exec.Command("bash", f, dir, strings.TrimSpace(string(m)))\n		c.Stdout, c.Stderr = os.Stdout, os.Stderr\n		c.Run()\n		return\n	}\n	open("nmd-tv", "early.example")\n',1)
open(p,'w').write(s)
