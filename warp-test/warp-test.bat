@echo off
chcp 866 >nul
cd /d "%~dp0"
title warp-test

if not exist warp-test.exe goto noexe
if not exist *-server.conf goto noconf

echo Поиск хороших адресов WARP для твоей сети.
echo Сначала выключи VPN в WG Tunnel.
echo.
echo Нажми Enter, чтобы оставить значение в скобках.
echo.

:askbest
set "BEST=5"
echo Сколько лучших конфигов сохранить в папку best.
echo Работает всегда один, остальные запасные.
set /p "BEST=-best (5): "
if not defined BEST set "BEST=5"
for /f "delims=0123456789" %%a in ("%BEST%") do goto badbest
echo.

:askn
set "N=10"
echo Сколько случайных адресов проверить, кроме тех, что в файлах.
echo Больше адресов - больше выбор, но дольше: 10 - около 3 минут, 30 - около 7.
set /p "N=-n (10): "
if not defined N set "N=10"
for /f "delims=0123456789" %%a in ("%N%") do goto badn
echo.

:asklong
set "LONG=5"
echo Сколько минут держать каждый хороший адрес, чтобы отсеять те, что потом обрываются.
echo Лучше не меньше 4. При 5 минутах и 5 конфигах вся проверка идёт около 30 минут.
echo 0 - без долгой проверки.
set /p "LONG=-long (5): "
if not defined LONG set "LONG=5"
for /f "delims=0123456789" %%a in ("%LONG%") do goto badlong
echo.

warp-test.exe -best %BEST% -n %N% -long %LONG%
exit /b

:badbest
echo Нужно целое число, например 8.
echo.
goto askbest

:badn
echo Нужно целое число, например 20.
echo.
goto askn

:badlong
echo Нужно целое число, например 10.
echo.
goto asklong

:noexe
echo Нет файла warp-test.exe. Положи его в эту же папку:
echo %~dp0
pause
exit /b 1

:noconf
echo Нет файлов *-server.conf. Распакуй архив с конфигами в эту же папку:
echo %~dp0
pause
exit /b 1
