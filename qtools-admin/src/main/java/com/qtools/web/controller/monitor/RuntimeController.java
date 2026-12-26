package com.qtools.web.controller.monitor;

import org.springframework.security.access.prepost.PreAuthorize;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import com.qtools.common.annotation.Log;
import com.qtools.common.core.domain.AjaxResult;
import com.qtools.common.enums.BusinessType;
import com.qtools.web.service.RuntimeMonitorService;

/**
 * 运行状态：重签 sidecar（8765）与 QToolsWatchdog 计划任务的监控和启停。
 */
@RestController
@RequestMapping("/monitor/runtime")
public class RuntimeController
{
    private final RuntimeMonitorService runtimeService;

    public RuntimeController(RuntimeMonitorService runtimeService)
    {
        this.runtimeService = runtimeService;
    }

    @PreAuthorize("@ss.hasPermi('monitor:runtime:list')")
    @GetMapping("/overview")
    public AjaxResult overview()
    {
        return AjaxResult.success(runtimeService.overview());
    }

    @PreAuthorize("@ss.hasPermi('monitor:runtime:list')")
    @GetMapping("/logs")
    public AjaxResult logs(@RequestParam(value = "service", required = false, defaultValue = "sidecar") String service,
            @RequestParam(value = "lines", required = false, defaultValue = "100") Integer lines)
    {
        try
        {
            return AjaxResult.success(runtimeService.logs(service, lines));
        }
        catch (IllegalArgumentException e)
        {
            return AjaxResult.error(e.getMessage());
        }
    }

    @PreAuthorize("@ss.hasPermi('monitor:runtime:operate')")
    @Log(title = "运行状态", businessType = BusinessType.OTHER)
    @PostMapping("/sidecar/start")
    public AjaxResult startSidecar()
    {
        return operate(() -> runtimeService.startSidecar());
    }

    @PreAuthorize("@ss.hasPermi('monitor:runtime:operate')")
    @Log(title = "运行状态", businessType = BusinessType.OTHER)
    @PostMapping("/sidecar/stop")
    public AjaxResult stopSidecar()
    {
        return operate(() -> runtimeService.stopSidecar());
    }

    @PreAuthorize("@ss.hasPermi('monitor:runtime:operate')")
    @Log(title = "运行状态", businessType = BusinessType.OTHER)
    @PostMapping("/sidecar/restart")
    public AjaxResult restartSidecar()
    {
        return operate(() -> runtimeService.restartSidecar());
    }

    @PreAuthorize("@ss.hasPermi('monitor:runtime:operate')")
    @Log(title = "运行状态", businessType = BusinessType.OTHER)
    @PostMapping("/watchdog/run")
    public AjaxResult runWatchdog()
    {
        return operate(() -> runtimeService.runWatchdog());
    }

    @PreAuthorize("@ss.hasPermi('monitor:runtime:operate')")
    @Log(title = "运行状态", businessType = BusinessType.OTHER)
    @PostMapping("/watchdog/enable")
    public AjaxResult enableWatchdog()
    {
        return operate(() -> runtimeService.enableWatchdog());
    }

    @PreAuthorize("@ss.hasPermi('monitor:runtime:operate')")
    @Log(title = "运行状态", businessType = BusinessType.OTHER)
    @PostMapping("/watchdog/disable")
    public AjaxResult disableWatchdog()
    {
        return operate(() -> runtimeService.disableWatchdog());
    }

    @PreAuthorize("@ss.hasPermi('monitor:runtime:operate')")
    @Log(title = "运行状态", businessType = BusinessType.OTHER)
    @PostMapping("/watchdog/register")
    public AjaxResult registerWatchdog()
    {
        return operate(() -> runtimeService.registerWatchdog());
    }

    private AjaxResult operate(Operation op)
    {
        try
        {
            return AjaxResult.success(op.run());
        }
        catch (Exception e)
        {
            String msg = e.getMessage();
            return AjaxResult.error(msg == null || msg.isBlank() ? e.toString() : msg);
        }
    }

    @FunctionalInterface
    private interface Operation
    {
        String run() throws Exception;
    }
}
