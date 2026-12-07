@echo off
echo 正在设置 WSL 端口转发...
echo.

REM 获取 WSL IP
for /f "tokens=*" %%i in ('wsl -d Ubuntu -- bash -lc "hostname -I ^| awk '{print $1}'"') do set WSL_IP=%%i

echo WSL IP: %WSL_IP%
echo.

REM 添加端口转发
netsh interface portproxy add v4tov4 listenport=6070 listenaddress=0.0.0.0 connectport=6070 connectaddress=%WSL_IP%

REM 添加防火墙规则
netsh advfirewall firewall add rule name="Zoekt 6070" dir=in action=allow protocol=TCP localport=6070

echo.
echo 完成！现在可以访问 http://localhost:6070
pause
