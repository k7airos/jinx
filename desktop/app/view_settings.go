package app

import (
	"fmt"
	"strings"

	"jinx-desktop/client"
	"jinx-desktop/components"
	"jinx-desktop/theme"
	"jinx-desktop/version"

	"github.com/egoist/mygo/ui"
)

func (s *Store) renderSettingsView(c *ui.Context, p theme.Palette) {
	ui.Column(c).FillWidth().Gap(18).Children(func() {
		// Active maintenance drain banner ONLY when active
		if s.Controls != nil && s.Controls.Maintenance != nil && s.Controls.Maintenance.Active {
			m := s.Controls.Maintenance
			components.CardWithHeader(c, p, "系统维护排空中",
				"排空期间不再接收新任务，等待在途任务安全完成",
				func() {
					components.StatusPill(c, p, components.MaintenanceStageLabel(m.Stage), components.ToneWarn)
				}, func() {
					ui.Column(c).FillWidth().Gap(10).Children(func() {
						ui.Text(c, fmt.Sprintf("当前阶段：%s · 待处理任务 %d", components.MaintenanceStageLabel(m.Stage), m.Counts.UnresolvedRuns)).
							FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(p.TextSecondary)
						ui.Progress(c, -1).Height(6).Background(p.Border).TextColor(p.Accent).Label("系统排空进度")
						ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
							msg := "系统正在安全排空在途任务，排空完成后即可继续维护。"
							if len(m.Blockers) > 0 {
								msg = "当前存在阻塞项：" + strings.Join(m.Blockers, "；")
							}
							ui.Text(c, msg).FontSize(12.5).TextColor(p.TextSecondary).Grow(1)
							ui.Row(c).Gap(8).Shrink(0).Children(func() {
								if components.SecondaryButton(c, "maint_cancel", "取消维护").Disabled(s.Busy).Clicked() {
									s.MaintainAction(c, m.MaintenanceID, false)
								}
								if components.PrimaryButton(c, "maint_continue", "继续维护").Disabled(s.Busy).Clicked() {
									s.MaintainAction(c, m.MaintenanceID, true)
								}
							})
						})
					})
				})
		}

		// 1. 紧急总闸 (Global Pause / Resume)
		paused := s.IsGlobalPaused()
		components.CardWithHeader(c, p, "紧急总闸", "一键暂停或恢复所有渠道的 AI 自动回复工作", func() {
			if paused {
				components.StatusPill(c, p, "已全部暂停", components.ToneWarn)
			} else {
				components.StatusPill(c, p, "正常值守中", components.ToneOK)
			}
		}, func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
				desc := "当前各渠道按配置正常运行。如需临时停机检查，可一键暂停全部 AI 自动工作。"
				if paused {
					desc = "当前已全局暂停，AI 不会自动回复任何消息。确认无误后点击右侧恢复正常工作。"
				}
				ui.Text(c, desc).FontSize(12.5).TextColor(p.TextSecondary).Grow(1)
				if paused {
					if components.PrimaryButton(c, "settings_global_resume", "恢复正常工作").Disabled(s.Busy).Clicked() {
						s.ToggleGlobalPause(c, false)
					}
				} else {
					if components.DangerButton(c, p, "settings_global_pause", "全部暂停工作").Disabled(s.Busy).Clicked() {
						s.ToggleGlobalPause(c, true)
					}
				}
			})
		})

		// 2. 渠道运行模式总控 (B站 / V2EX / 全局 试运行 vs 正式对外发信)
		components.CardWithHeader(c, p, "渠道运行模式总控", "切换为试运行将立即生效；开启正式对外发信需二次确认", nil, func() {
			components.DataList(c, p, func() {
				// Global default mode
				globalDry := s.IsGlobalDryRun()
				s.renderModeControlRow(c, p, "global", "全局默认模式", "未单独设置模式的群聊与目标将遵循此默认模式", globalDry, func(targetDry bool) {
					s.RequestGlobalModeSwitch(c, targetDry)
				})

				// Connector-level mode controls (Bilibili / V2EX)
				for _, conn := range s.Connectors {
					if conn.DryRun == nil {
						continue
					}
					cCopy := conn
					name := components.HumanPlatformLabel(conn.Platform)
					desc := "控制该渠道所有监控目标是否允许对外发出真实评论"
					s.renderModeControlRow(c, p, conn.Platform, name, desc, *conn.DryRun, func(targetDry bool) {
						s.RequestConnectorModeSwitch(c, cCopy, targetDry)
					})
				}
			})
		})

		// 3. 系统健康简报 (Calm 4-row plain Chinese status list)
		components.CardWithHeader(c, p, "系统健康简报", "核心组件运行状况一览", func() {
			ui.Box(c).PaddingX(8).PaddingY(3).Radius(999).Background(p.MutedSoft).Border(1, p.Border).Shrink(0).Children(func() {
				ui.Text(c, "版本 "+version.Display()).Font("monospace").FontSize(11.5).FontWeight(500).FontFeatures("tnum").TextColor(p.Muted).SingleLine()
			})
		}, func() {
			components.DataList(c, p, func() {
				for _, row := range s.buildHealthBriefRows() {
					ui.Row(c).FillWidth().PaddingY(10).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
						ui.Column(c).Grow(1).Gap(2).Children(func() {
							ui.Text(c, row.name).FontSize(13).FontWeight(600).TextColor(p.Text)
							ui.Text(c, row.detail).FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted)
						})
						components.StatusPill(c, p, row.status, row.tone)
					})
				}
			})
		})

		// 4. 折叠区「高级运维与连接设置」(collapsed by default)
		components.CardWithHeader(c, p, "高级运维与连接设置", "数据源切换、后台组件启停、AI 模型路由与历史配置恢复", func() {
			lbl := "展开高级设置"
			if s.AdvancedSettingsOpen {
				lbl = "收起高级设置"
			}
			if components.GhostButton(c, p, "settings_toggle_adv", lbl).Clicked() {
				s.AdvancedSettingsOpen = !s.AdvancedSettingsOpen
			}
		}, func() {
			if !s.AdvancedSettingsOpen {
				ui.Text(c, "常规运营无需调整此处。如需切换数据源、重启后台组件或恢复历史配置，请点击右上角展开。").
					FontSize(12).TextColor(p.TextMuted)
				return
			}
			s.renderAdvancedSettingsBody(c, p)
		})
	})
}

func (s *Store) renderModeControlRow(c *ui.Context, p theme.Palette, key, title, desc string, isDryRun bool, onSwitch func(targetDryRun bool)) {
	ui.Row(c).Key("mode_row_"+key).FillWidth().PaddingY(12).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Column(c).Grow(1).Gap(3).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(13.5).FontWeight(600).TextColor(p.Text)
				if isDryRun {
					components.StatusPill(c, p, "试运行", components.ToneWarn)
				} else {
					components.StatusPill(c, p, "正式对外发信", components.ToneOK)
				}
			})
			ui.Text(c, desc).FontSize(11.5).TextColor(p.TextMuted)
		})
		if isDryRun {
			if components.AccentOutlineButton(c, p, "mode_live_"+key, "开启正式发信").
				Label("开启正式发信 " + title).Disabled(s.Busy).Clicked() {
				onSwitch(false)
			}
		} else {
			if components.SecondaryButton(c, "mode_dry_"+key, "切回试运行").
				Label("切回试运行 " + title).Disabled(s.Busy).Clicked() {
				onSwitch(true)
			}
		}
	})
}

type healthBriefRow struct {
	name   string
	detail string
	status string
	tone   components.Tone
}

func (s *Store) buildHealthBriefRows() []healthBriefRow {
	findSvc := func(id string) *client.ServiceView {
		for i := range s.Services {
			if s.Services[i].ID == id {
				return &s.Services[i]
			}
		}
		return nil
	}
	mapHealth := func(svc *client.ServiceView, okDesc, warnDesc string) (string, string, components.Tone) {
		if svc == nil {
			return "正常", okDesc, components.ToneOK
		}
		switch svc.Health {
		case "ready", "running", "fresh":
			return "运行正常", okDesc, components.ToneOK
		case "not_ready", "degraded", "draining", "stale":
			return "需关注", warnDesc, components.ToneWarn
		case "unreachable", "failed", "disconnected", "error":
			return "连接异常", warnDesc, components.ToneDanger
		default:
			return "待就绪", warnDesc, components.ToneNeutral
		}
	}

	relaySt, relayDesc, relayTone := mapHealth(findSvc("relay"), "正在实时接收微信群消息", "微信消息通道暂未就绪")
	dispSt, dispDesc, dispTone := mapHealth(findSvc("dispatcher"), "正在正常分析消息并调度回复", "AI 调度引擎响应延迟或异常")
	bridgeSt, bridgeDesc, bridgeTone := mapHealth(findSvc("bridge"), "回复发送通道连接稳定", "发送通道暂不可用，请检查授权")

	connOnline, connTotal := 0, len(s.Connectors)
	for _, conn := range s.Connectors {
		if conn.State == "ready" || conn.State == "running" {
			connOnline++
		}
	}
	extSt, extDesc, extTone := "运行正常", fmt.Sprintf("%d/%d 个外部渠道抓取器在线", connOnline, connTotal), components.ToneOK
	if connTotal == 0 {
		extSt, extDesc, extTone = "未配置", "暂未接入外部平台抓取器", components.ToneNeutral
	} else if connOnline < connTotal {
		extSt, extTone = "部分离线", components.ToneWarn
	}

	return []healthBriefRow{
		{name: "消息采集通道", detail: relayDesc, status: relaySt, tone: relayTone},
		{name: "AI 调度引擎", detail: dispDesc, status: dispSt, tone: dispTone},
		{name: "发送通道", detail: bridgeDesc, status: bridgeSt, tone: bridgeTone},
		{name: "外部抓取器", detail: extDesc, status: extSt, tone: extTone},
	}
}

func (s *Store) renderAdvancedSettingsBody(c *ui.Context, p theme.Palette) {
	ui.Column(c).FillWidth().Gap(18).Children(func() {
		// A. Connection Mode Switcher
		components.SubtlePanel(p, ui.Column(c).FillWidth().Padding(14).Gap(10)).Children(func() {
			ui.Text(c, "数据源连接方式").FontSize(13).FontWeight(600).TextColor(p.Text)
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				components.SegmentedControl(c, p, "adv_conn_mode", &s.ConnMode, false, "本地服务", "沙盒演示")
				if s.ConnMode == 0 {
					ui.TextInput(c.Key("adv_conn_url"), &s.ConnAPIURL).Placeholder("http://127.0.0.1:8090").Grow(1)
				} else {
					ui.Select(c.Key("adv_conn_scen"), &s.ConnScenario, []string{"标准演示", "维护与降级演示", "配置冲突演示", "待核对异常演示"}).Width(180)
				}
				if components.AccentOutlineButton(c, p, "adv_conn_apply", "应用连接").Disabled(s.Busy).Clicked() {
					s.ApplyConnectionSettings(c)
				}
			})
		})

		// B. Service Lifecycle Controls
		components.SubtlePanel(p, ui.Column(c).FillWidth().Padding(14).Gap(8)).Children(func() {
			ui.Text(c, "后台服务启停管理").FontSize(13).FontWeight(600).TextColor(p.Text)
			if len(s.Services) == 0 {
				ui.Text(c, "暂无可管理的后台服务组件").FontSize(12).TextColor(p.TextMuted)
			} else {
				components.DataList(c, p, func() {
					for i, svc := range s.Services {
						svcID := svc.ID
						ui.Row(c).Key(fmt.Sprintf("adv_svc_%d_%s", i, svcID)).FillWidth().PaddingY(8).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, components.ServiceDisplayName(svcID)).FontSize(12.5).FontWeight(600).TextColor(p.Text)
								components.HealthPill(c, p, svc.Health)
							})
							ui.Row(c).Gap(6).Children(func() {
								for _, act := range []struct {
									kind  string
									label string
								}{{"start", "启动"}, {"stop", "停止"}, {"restart", "重启"}} {
									avail := svc.Actions[act.kind]
									if !avail.Supported {
										continue
									}
									btnKey := fmt.Sprintf("svc_%s_%s", svcID, act.kind)
									var btn ui.Element
									if act.kind == "stop" {
										btn = components.DangerButton(c, p, btnKey, act.label)
									} else {
										btn = components.SecondaryButton(c, btnKey, act.label)
									}
									if btn.Disabled(s.Busy || !avail.Enabled).Clicked() {
										s.PlanServiceAction(c, svcID, act.kind)
									}
								}
							})
						})
					}
				})
			}
		})

		// C. AI Execution Engine & Model Routing Overview
		components.SubtlePanel(p, ui.Column(c).FillWidth().Padding(14).Gap(8)).Children(func() {
			ui.Text(c, "AI 执行引擎与模型路由概览").FontSize(13).FontWeight(600).TextColor(p.Text)
			if len(s.Backends) == 0 {
				ui.Text(c, "当前使用内置默认 AI 执行链路").FontSize(12).TextColor(p.TextMuted)
			} else {
				components.DataList(c, p, func() {
					for i, bk := range s.Backends {
						ui.Row(c).Key(fmt.Sprintf("adv_bk_%d_%s", i, bk.ID)).FillWidth().PaddingY(8).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
							ui.Column(c).Grow(1).Gap(2).Children(func() {
								ui.Text(c, components.BackendDisplayName(bk.ID)).FontSize(12.5).FontWeight(600).TextColor(p.Text)
								models := make([]string, 0, len(bk.Models))
								for _, m := range bk.Models {
									models = append(models, nonEmptyOr(m.Label, m.ID))
								}
								ui.Text(c, "可用模型："+nonEmptyOr(strings.Join(models, "、"), "默认模型")).FontSize(11.5).TextColor(p.TextMuted)
							})
							if bk.Available {
								components.StatusPill(c, p, "可用", components.ToneOK)
							} else {
								components.StatusPill(c, p, "不可用", components.ToneDanger)
							}
						})
					}
				})
			}
			if s.ExecutionSnap != nil && len(s.ExecutionSnap.Config.Groups) > 0 {
				ui.Text(c, fmt.Sprintf("已配置 %d 个目标的专属模型路由策略", len(s.ExecutionSnap.Config.Groups))).
					FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted)
			}
		})

		// D. Historical Configuration Changes & Rollback
		components.SubtlePanel(p, ui.Column(c).FillWidth().Padding(14).Gap(8)).Children(func() {
			ui.Text(c, "历史配置变更记录").FontSize(13).FontWeight(600).TextColor(p.Text)
			if s.ChangesPage == nil || len(s.ChangesPage.Data.Items) == 0 {
				ui.Text(c, "暂无历史配置变更记录").FontSize(12).TextColor(p.TextMuted)
			} else {
				components.DataList(c, p, func() {
					for i, ch := range s.ChangesPage.Data.Items {
						if i >= 8 {
							break
						}
						rec := ch
						ui.Row(c).Key(fmt.Sprintf("adv_chg_%d_%s", i, ch.ID)).FillWidth().PaddingY(8).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
							ui.Column(c).Grow(1).Gap(2).Children(func() {
								ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
									ui.Text(c, components.FormatLocalDateTime(&ch.CreatedAt)).FontSize(12).FontFeatures("tnum").FontWeight(500).TextColor(p.Text)
									components.TagPill(c, p, components.OriginLabel(ch.Origin), components.ToneNeutral)
								})
								summary := ch.Operation.Summary
								if strings.TrimSpace(summary) == "" {
									summary = fmt.Sprintf("涉及 %d 项配置调整", len(ch.Changes))
								}
								ui.Text(c, summary).FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted)
							})
							if components.SecondaryButton(c, fmt.Sprintf("adv_rb_%d", i), "恢复此版本").Disabled(s.Busy).Clicked() {
								s.PlanRollback(c, rec)
							}
						})
					}
				})
			}
		})
	})
}
