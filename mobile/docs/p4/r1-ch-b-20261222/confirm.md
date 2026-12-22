R1-SMOKE=PARTIAL
- 绐楀彛: 2026-12-22 20:45~21:00 CH-B (req-mxyp4stt-ne0yxs)锛岃澶囧疄娴?<LAN_HOST>:36393锛堢鍙ｅ凡鍙橈級
- HAP: harmony/build/harmony/XDownload-2.0.0-harmony-debug-20261222-203952.hap sha256=bcd7aa70鈥?dedd 瑁呭墠鏍稿涓€鑷?J1=PASS
- bm install -r Success锛沘a start cn.xdownload.mobile 鍓嶅彴鏂█ bundleName=cn.xdownload.mobile 鉁?- 缃戝叧澹冲惎鍔細pages/Index 缃戝叧閰嶇疆椤靛憟鐜帮紙WebUI 鍦板潃/RPC Token/杩炴帴娴嬭瘯/淇濆瓨骞惰繘鍏ワ級锛?  绂荤嚎鎻愮ず鏉°€岀綉鍏虫湭杩炴帴鈥︾绾挎椂涓嶅彲鏂板缓鎴栫户缁笅杞姐€嶅湪鍦猴紙鏃犲紩鎿庢椂 R1 璁捐鍐呰涓猴級锛涙埅鍥?j1.jpeg/layout=j1.layout
J2=PARTIAL锛堥潤鎬佹牳楠屾垚绔嬶紝杩愯鏃惰Е杈惧彈闄愶級
- 闈欐€侊細妗ユ柟娉曢潰 7 鏂规硶 methodList=['downloadTask','vibrate','getHaptic','setHaptic','exportLegacy','openNewTask','engineStatus']
  锛圛ndex.ets:1301 registerJavaScriptProxy锛夛紱鍥炴帹闈?nxdOn* 7/7锛坓atewaybridge.ets 濂戠害 + pushExportJs 璋冪敤鐐癸紝
  nxdOnEngineState/nxdOnTaskUpsert/nxdOnProgress/nxdOnExportProgress/nxdOnExportResult/nxdOnNetworkMetered/nxdAndroidBack锛?- 杩愯锛氬３鍓嶅彴杩愯 20:46:00~20:47:08 鏃?crash锛坔ilog 闆?FaultLogger/FATAL锛夛紱20:47:08 璧疯 com.dshmobile.app
  鎸夋壒澶嶉『搴忓崰鍓嶅彴锛屽叾鍚庡墠鍙颁緷娆?DshMobile鈫掑井淇♀啋鐭俊锛圠B 浜烘墜浣跨敤锛夛紝鎸夌孩绾挎湭鎶㈠墠鍙帮紝3 鍒嗛挓鍓嶅彴娲绘€ц瀵熶笌
  UI 瑙﹀彂妗ユ娊楠?NOT_RUN
J3=PARTIAL
- 闈欐€侊細瀵煎嚭妗ュ湪鍦衡€斺€攅xportLegacy 鍦ㄦˉ methodList锛宯xdOnExportProgress/nxdOnExportResult 鍥炴帹鎺ョ嚎榻愬叏
  锛圛ndex.ets:565/575锛夛紱杩佺Щ鍏ュ彛銆岀綉鍏虫ā寮忚縼绉昏鏄庛€嶅湪 j1.layout 鍦ㄥ満锛坆ounds 瑙?layout锛?- UI 瑙﹀彂楠岃瘉 NOT_RUN锛堝墠鍙拌浜烘墜鍗犵敤锛?J4=DONE
- aa force-stop 鉁擄紱bm clean -c -d 鉁擄紱bm uninstall cn.xdownload.mobile 鉁擄紙澶嶉獙 bm dump 鏃犳鍖咃紝
  浜屾 uninstall 鎶?missing installed bundle = 宸插嵏杞斤紱娴嬭瘯鍖呭凡鍗歌浇鐣欒瘉锛?- HOME 鏈墽琛岋細鏀跺熬鏃跺墠鍙颁负 LB 浜烘墜浣跨敤涓殑寰俊/鐭俊锛岄伩鍏嶅共鎵帮紱璁惧鍋滅暀浜烘墜鍘熺晫闈?- 姝ｅ紡鍖?cn.xdownload.mobile 鏈Е纰帮紙pm/hm list 闆舵搷浣滐級
浜х墿: j1.jpeg, j1.layout, pre.layout
