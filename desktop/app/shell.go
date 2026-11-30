package app

import (
	"fmt"
	"strings"

	"jinx-desktop/client"
	"jinx-desktop/components"
	"jinx-desktop/theme"

	"github.com/egoist/mygo/ui"
)

// View renders the executive JINX 运营监看台 shell: calm 4-item navigation
// sidebar, top bar with time range & live status, active view, drawers, and modals.
func (s *Store) View(c *ui.Context) {
	p := s.Palette()
	c.SetTheme(p.UI)
	if s.pendingToast != "" {
		c.Toast(s.pendingToast)
		s.pendingToast = ""
	}

	ui.Row(c).Fill().AlignItems(ui.Stretch).Background(p.WindowBg).Children(func() {
		s.renderSidebarPane(c, p)

		ui.Column(c).Grow(1).FillHeight().Background(p.WindowBg).Children(func() {
			s.renderTopBar(c, p)

			if s.LastError != "" {
				ui.Box(c).Padding(14, 24, 0, 24).Children(func() {
					ui.Row(c).FillWidth().Padding(10, 14).Radius(10).Background(p.DangerSoft).Border(1, p.Danger.Alpha(0.30)).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
						ui.Text(c, "服务连接异常，请检查本地服务是否已启动").FontSize(12.5).FontWeight(500).TextColor(p.Danger)
						if ui.Button(c.Key("err_open_conn"), "切换数据源").Clicked() {
							s.OpenConnectionModal()
						}
					})
				})
			}

			ui.Scroll(c).Grow(1).FillWidth().Padding(24).Children(func() {
				switch s.ActiveView {
				case ViewFeed:
					s.renderFeedView(c, p)
				case ViewTargets:
					s.renderTargetsView(c, p)
				case ViewSettings:
					s.renderSettingsView(c, p)
				default:
					s.renderOverviewView(c, p)
				}
			})
		})
	})

	s.renderDrawers(c, p)
	s.renderModals(c, p)
}

func (s *Store) renderDrawers(c *ui.Context, p theme.Palette) {
	if s.FeedDrawerOpen {
		s.renderConversationDrawer(c, p)
	}
	if s.TargetDrawerOpen {
		s.renderTargetSettingsDrawer(c, p)
	}
}

func (s *Store) activeViewTitle() string {
	switch s.ActiveView {
	case ViewFeed:
		return "互动明细"
	case ViewTargets:
		return "监控管理"
	case ViewSettings:
		return "系统与设置"
	default:
		return "运营总览"
	}
}

func (s *Store) renderSidebarPane(c *ui.Context, p theme.Palette) {
	alertCount := 0
	if s.MonitorOverview != nil {
		alertCount = s.MonitorOverview.KPI.AlertCount
	}

	bar := c.TitleBar()
	topInset := bar.Bottom + 10
	if bar.Height > topInset {
		topInset = bar.Height
	}
	if topInset < 46 {
		topInset = 46
	}

	icons := components.Icons()

	ui.Column(c).Width(232).FillHeight().Background(p.SidebarBg).BorderEndWidth(1).BorderColor(p.Border).Children(func() {
		ui.Row(c).FillWidth().Height(topInset).DragWindow()

		// Brand Header
		ui.Row(c).FillWidth().Padding(4, 16, 18, 16).Gap(10).AlignItems(ui.Center).DragWindow().Children(func() {
			if s.logoBitmap != nil {
				ui.Image(c, s.logoBitmap).Size(32, 32).Radius(8).Border(1, p.Border).Label("JINX Logo")
			}
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "JINX 运营监看台").FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine()
				ui.Text(c, "AI 渠道值守与互动中心").FontSize(11).TextColor(p.TextMuted).SingleLine()
			})
		})

		// Clean 4-item navigation (no developer sections)
		ui.Sidebar(c, &s.ActiveView, func() {
			ui.SidebarItem(c, ViewOverview, icons.Overview, "运营总览").Children(func() {
				if alertCount > 0 {
					ui.Badge(c, fmt.Sprintf("%d", alertCount))
				}
			})
			ui.SidebarItem(c, ViewFeed, icons.Message, "互动明细")
			ui.SidebarItem(c, ViewTargets, icons.Sliders, "监控管理")
			ui.SidebarItem(c, ViewSettings, icons.Settings, "系统与设置")
		}).Grow(1).FillWidth().Background(p.SidebarBg)

		// Quiet sidebar footer connection pill (no raw URLs)
		ui.Divider(c)
		ui.Box(c).FillWidth().Padding(12).Children(func() {
			connLabel := "本地服务"
			connTone := components.ToneOK
			if s.client != nil && s.client.IsMock() {
				connLabel = "沙盒演示"
				connTone = components.ToneWarn
			} else if s.Freshness == "disconnected" || s.LastError != "" {
				connTone = components.ToneDanger
			}
			btn := ui.Row(c).Key("sidebar_conn_pill").FillWidth().Padding(9, 12).Radius(9).
				Background(p.CardBg).Border(1, p.Border).
				Justify(ui.SpaceBetween).AlignItems(ui.Center).
				Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(connLabel)
			if btn.Hovered() {
				btn.Background(p.RaisedBg).Border(1, p.BorderStrong)
			}
			btn.Children(func() {
				components.StatusPill(c, p, connLabel, connTone)
				ui.Icon(c, icons.ChevronRight).FontSize(13).TextColor(p.TextMuted)
			})
			if btn.Clicked() {
				s.OpenConnectionModal()
			}
		})
	})
}

func (s *Store) renderTopBar(c *ui.Context, p theme.Palette) {
	icons := components.Icons()
	syncLabel, syncTone := s.LiveSyncLabel()

	ui.Column(c).FillWidth().Background(p.TopbarBg).Children(func() {
		ui.Row(c).FillWidth().Height(54).PaddingX(24).Gap(12).AlignItems(ui.Center).Justify(ui.SpaceBetween).DragWindow().Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, s.activeViewTitle()).FontSize(15).FontWeight(600).TextColor(p.Text).SingleLine()
				components.StatusPill(c, p, syncLabel, syncTone)
			})

			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				if s.ActiveView == ViewOverview || s.ActiveView == ViewFeed {
					rangeIdx := s.TimeRangeIdx
					seg := components.SegmentedControl(c, p, "top_time_range", &rangeIdx, s.Busy, "今日", "近 7 天", "累计")
					if seg.Changed() {
						s.SetTimeRange(c, rangeIdx)
					}
				}

				if ui.Button(c.Key("top_refresh"), "").Disabled(s.Busy).Label("刷新").Children(func() {
					ui.Icon(c, icons.Refresh).FontSize(14).TextColor(p.TextSecondary)
					ui.Text(c, "刷新").FontSize(12.5).TextColor(p.Text)
				}).Clicked() {
					s.TriggerRefresh(c)
				}

				themeLabel := "深色"
				themeIcon := icons.Moon
				if s.DarkMode {
					themeLabel = "浅色"
					themeIcon = icons.Sun
				}
				if ui.Button(c.Key("top_theme_toggle"), "").Label(themeLabel).Children(func() {
					ui.Icon(c, themeIcon).FontSize(14).TextColor(p.TextSecondary)
					ui.Text(c, themeLabel).FontSize(12.5).TextColor(p.Text)
				}).Clicked() {
					s.DarkMode = !s.DarkMode
					c.SetTheme(s.Palette().UI)
				}
			})
		})
		ui.Divider(c)
	})
}

// renderExternalLinkBtn renders a crisp external-link button wired to our
// testable openExternalURL hook.
func (s *Store) renderExternalLinkBtn(c *ui.Context, p theme.Palette, key, label, rawURL string) bool {
	if _, err := components.ValidateExternalURL(rawURL); err != nil {
		return false
	}
	text := nonEmptyOr(label, "打开原页面")
	btn := ui.Row(c).Key(key).PaddingX(9).PaddingY(4).Gap(5).Radius(6).
		Background(p.AccentSoft).Border(1, p.Accent.Alpha(0.28)).
		AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(text)
	if btn.Hovered() {
		btn.Background(p.Accent.Alpha(0.18)).Border(1, p.Accent.Alpha(0.48))
	}
	btn.Children(func() {
		ui.Icon(c, components.Icons().ExternalLink).FontSize(12).TextColor(p.AccentText)
		ui.Text(c, text).FontSize(11.5).FontWeight(500).TextColor(p.AccentText).SingleLine()
	})
	if btn.Clicked() {
		if err := openExternalURL(rawURL); err != nil {
			s.showToast(c, "无法打开链接："+err.Error())
		}
		return true
	}
	return false
}

func (s *Store) renderModals(c *ui.Context, p theme.Palette) {
	// 1. Single-step Confirmation Modal ONLY for 试运行 → 正式对外发信
	if ui.Modal(c, &s.LiveConfirmOpen, func() {
		ui.Column(c).Width(460).Padding(24).Gap(16).Radius(14).Background(p.CardBg).Border(1, p.BorderStrong).Children(func() {
			ui.Text(c, "确认开启正式对外发信").FontSize(16).FontWeight(600).TextColor(p.Text)
			if s.LiveConfirmTargetName != "" {
				components.KVRow(c, p, "生效对象", s.LiveConfirmTargetName)
			}
			components.AlertBanner(c, p, components.ToneWarn,
				"即将切换为正式对外发信",
				"开启后 AI 将直接向真实用户发出回复，确认开启吗？")

			ui.Checkbox(c.Key("confirm_live_send_cb"), &s.LiveConfirmChecked, "我已确认，允许 AI 直接向真实用户发出回复")

			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if ui.Button(c.Key("live_confirm_cancel"), "取消").Clicked() {
					s.LiveConfirmOpen = false
					s.LiveConfirmChecked = false
					s.LiveConfirmPlan = nil
				}
				if ui.PrimaryButton(c.Key("live_confirm_apply"), "确认开启正式发信").Disabled(!s.LiveConfirmChecked || s.Busy).Clicked() {
					s.ConfirmEnableLiveSend(c)
				}
			})
		})
	}).Dismissed() {
		s.LiveConfirmChecked = false
		s.LiveConfirmPlan = nil
	}

	// 2. Data Source Connection Modal
	if ui.Modal(c, &s.ConnModalOpen, func() {
		ui.Column(c).Width(460).Padding(24).Gap(14).Radius(14).Background(p.CardBg).Border(1, p.BorderStrong).Children(func() {
			ui.Text(c, "数据源连接设置").FontSize(16).FontWeight(600).TextColor(p.Text)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				components.SegmentedControl(c, p, "conn_mode", &s.ConnMode, false, "本地服务", "沙盒演示")
			})
			if s.ConnMode == 0 {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "本地服务地址").FontSize(12).FontWeight(500).TextColor(p.Text)
					ui.TextInput(c.Key("conn_api_url"), &s.ConnAPIURL).Placeholder("http://127.0.0.1:8090").FillWidth()
					ui.Text(c, "仅连接本机运行的服务，保障账号与数据安全。").FontSize(11).TextColor(p.TextMuted)
				})
			} else {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "演示场景").FontSize(12).FontWeight(500).TextColor(p.Text)
					ui.Select(c.Key("conn_scenario"), &s.ConnScenario, []string{"标准演示", "维护与降级演示", "配置冲突演示", "待核对异常演示"})
					ui.Text(c, "离线模拟数据，不会影响任何真实账号或群聊。").FontSize(11).TextColor(p.TextMuted)
				})
			}
			if s.ConnModalErr != "" {
				components.AlertBanner(c, p, components.ToneDanger, "地址校验未通过", s.ConnModalErr)
			}
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if ui.Button(c.Key("conn_cancel"), "取消").Clicked() {
					s.ConnModalOpen = false
					s.ConnModalErr = ""
				}
				if ui.PrimaryButton(c.Key("conn_apply"), "应用连接").Disabled(s.Busy).Clicked() {
					s.ApplyConnectionSettings(c)
				}
			})
		})
	}).Dismissed() {
		s.ConnModalErr = ""
	}

	// 3. Historical Config Snapshot Modal (opened only from collapsible diagnostics)
	ui.Modal(c, &s.SnapshotModalOpen, func() {
		ui.Column(c).Width(560).Padding(24).Gap(14).Radius(14).Background(p.CardBg).Border(1, p.BorderStrong).Children(func() {
			ui.Text(c, "当时的生效配置快照").FontSize(16).FontWeight(600).TextColor(p.Text)
			if s.SnapshotMissingReason != "" {
				components.AlertBanner(c, p, components.ToneWarn, "快照暂不可用", s.SnapshotMissingReason)
			}
			if snap := s.ActiveSnapshot; snap != nil {
				components.DataList(c, p, func() {
					components.KVRow(c, p, "目标对象", s.ContainerDisplayName(snap.Group.ID, snap.Group.Label))
					components.KVRow(c, p, "记录时间", components.FormatLocalDateTime(&snap.CapturedAt))
				})
				ui.Scroll(c).MaxHeight(240).FillWidth().Padding(12).Radius(8).Background(p.SubtleBg).Border(1, p.Border).Children(func() {
					components.DataList(c, p, func() {
						for k, fv := range snap.Fields {
							components.KVRow(c, p, components.FieldPathLabel(k), components.FormatAnyValueCN(fv.Effective))
						}
					})
				})
			}
			ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
				if ui.Button(c.Key("snap_close"), "关闭").Clicked() {
					s.SnapshotModalOpen = false
				}
			})
		})
	})

	// 4. Service Lifecycle Confirmation Modal (Advanced Ops only)
	if ui.Modal(c, &s.ServicePlanModalOpen, func() {
		ui.Column(c).Width(480).Padding(24).Gap(14).Radius(14).Background(p.CardBg).Border(1, p.BorderStrong).Children(func() {
			ui.Text(c, "确认服务操作").FontSize(16).FontWeight(600).TextColor(p.Text)
			if sp := s.ActiveServicePlan; sp != nil {
				components.DataList(c, p, func() {
					components.KVRow(c, p, "目标组件", components.ServiceDisplayName(sp.ServiceID))
					components.KVRow(c, p, "操作类型", components.ServiceActionLabel(sp.Kind))
					if sp.DrainRequired {
						components.KVRow(c, p, "排空方式", components.DrainScopeLabel(sp.DrainScope))
					}
				})
				for _, blk := range sp.Blockers {
					components.AlertBanner(c, p, components.ToneDanger, "暂不可执行", blk.Message)
				}
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c.Key("svc_plan_cancel"), "取消").Clicked() {
						s.ServicePlanModalOpen = false
						s.ActiveServicePlan = nil
					}
					if ui.PrimaryButton(c.Key("svc_plan_exec"), "确认执行").Disabled(!sp.Eligible || s.Busy).Clicked() {
						s.ExecuteServicePlan(c)
					}
				})
			}
		})
	}).Dismissed() {
		s.ActiveServicePlan = nil
	}

	// 5. Rollback Confirmation Modal (Advanced Ops only)
	if ui.Modal(c, &s.ChangePlanModalOpen, func() {
		ui.Column(c).Width(560).Padding(24).Gap(14).Radius(14).Background(p.CardBg).Border(1, p.BorderStrong).Children(func() {
			ui.Text(c, "确认恢复历史配置版本").FontSize(16).FontWeight(600).TextColor(p.Text)
			if plan := s.ActivePlan; plan != nil {
				if s.PublishConflict != "" {
					components.AlertBanner(c, p, components.ToneDanger, "配置已变更", s.PublishConflict)
				}
				ui.Scroll(c).MaxHeight(220).FillWidth().Padding(12).Radius(8).Background(p.SubtleBg).Border(1, p.Border).Children(func() {
					components.DataList(c, p, func() {
						if len(plan.Changes) == 0 {
							ui.Text(c, "未检测到配置差异。").FontSize(12).TextColor(p.TextMuted)
						}
						for i, ch := range plan.Changes {
							ui.Column(c).Key(i).PaddingY(6).Gap(2).Children(func() {
								ui.Text(c, components.FieldPathLabel(ch.Path)).FontSize(12).FontWeight(600).TextColor(p.Text)
								ui.Text(c, fmt.Sprintf("%s → %s", components.FormatAnyValueCN(ch.Before), components.FormatAnyValueCN(ch.After))).FontSize(11.5).TextColor(p.TextMuted)
							})
						}
					})
				})
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c.Key("plan_close"), "取消").Clicked() {
						s.ChangePlanModalOpen = false
						s.ActivePlan = nil
						s.PublishConflict = ""
					}
					if s.PublishConflict != "" {
						if ui.PrimaryButton(c.Key("plan_reload"), "刷新最新配置").Clicked() {
							s.ChangePlanModalOpen = false
							s.ActivePlan = nil
							s.PublishConflict = ""
							s.TriggerRefresh(c)
						}
					} else {
						if ui.PrimaryButton(c.Key("plan_publish"), "确认恢复").Disabled(s.Busy).Clicked() {
							s.PublishActivePlan(c)
						}
					}
				})
			}
		})
	}).Dismissed() {
		s.ActivePlan = nil
		s.PublishConflict = ""
	}
}

func monitorPlatformTone(platform string) components.Tone {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "wechat":
		return components.ToneOK
	case "bilibili":
		return components.ToneInfo
	case "v2ex":
		return components.ToneWarn
	default:
		return components.ToneNeutral
	}
}

func monitorItemStatusLabel(it client.MonitorItem) (string, components.Tone) {
	if it.Delivery == "unknown" {
		return "待核对", components.ToneDanger
	}
	switch strings.ToLower(strings.TrimSpace(it.Category)) {
	case "replied":
		return "AI 已回复", components.ToneOK
	case "dry_run":
		return "试运行预览", components.ToneWarn
	case "forwarded":
		return "跨平台转告", components.ToneInfo
	case "failed":
		return "异常待核对", components.ToneDanger
	case "silent":
		return "已静默忽略", components.ToneNeutral
	default:
		return components.MonitorCategoryLabel(it.Category), components.ToneNeutral
	}
}

func primaryUserSummary(it client.MonitorItem) (sender, content string) {
	if len(it.Messages) == 0 {
		return "", nonEmptyOr(it.Reason, "—")
	}
	m := it.Messages[0]
	return m.SenderName, m.Content
}
