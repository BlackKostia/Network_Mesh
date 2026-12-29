import socket,json,subprocess,time,sys
who,limit,label=sys.argv[1],float(sys.argv[2]),sys.argv[3]
end=time.time()+limit; S='/run/network-mesh-names.sock'; U='network-mesh-names.service'
sh=lambda c: subprocess.run(c,shell=True,capture_output=True,text=True).stdout
base=open('/etc/hosts').read(); n=bad=0; t=[]
while time.time()<end:
    n+=1
    for _ in range(50):
        try:
            s=socket.socket(socket.AF_UNIX); s.settimeout(5); s.connect(S); s.sendall(json.dumps({"hosts":{"nas.tsm":"198.18.0.%d"%(n%200+1)}}).encode()+b'\n')
            if s.recv(9)==b'ok\n': break
        except OSError as e: print(e)
        s.close(); time.sleep(.1)
    time.sleep((n%7)*.01)
    since=time.time()
    subprocess.run(['systemctl','kill','-s','KILL','--kill-whom='+who,U])
    a=time.time()
    while time.time()-a<3 and open('/etc/hosts').read()!=base: time.sleep(.005)
    if open('/etc/hosts').read()!=base:
        bad+=1
        if bad<4:
            print('BAD',n,open('/etc/hosts').read()); print(sh('systemctl show %s -p Result,ExecStopPost,ExecMainStatus,NRestarts,ActiveState'%U))
            print(sh("journalctl --no-pager -o short-precise --since=@%f | tail -90"%(since-.05)))
        subprocess.run(['/usr/bin/network-mesh','namesservice','clean'])
    else: t.append(time.time()-a)
    s.close()
print('RESULT',label,who,'rounds',n,'bad',bad,'slowest %.3f'%max(t or [0]))
