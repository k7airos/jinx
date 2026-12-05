package app

import (
	"fmt"
	"strings"

	"jinx-desktop/client"
	"jinx-desktop/components"
	"jinx-desktop/theme"

	"github.com/egoist/mygo/ui"
)

func (s *Store) renderOverviewView(c *ui.Context, p theme.Palette) {
	mo := s.MonitorOverview
	if mo == nil {
		components.OverviewSkeleton(c, p)
		return
	}

	icons := components.Icons()

	ui.Column(c).FillWidth().Gap(20).Children(func() {
		// Global Pause Banner if active
		if s.IsGlobalPaused() {
			ui.Row(c).FillWidth().Padding(12, 16).Radius(12).Background(p.WarnSoft).Border(1, p.Warn.Alpha(0.32)).
				Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					components.SFIcon(c, "pause.circle.fill", icons.Pause, 15, p.Warn)
					ui.Text(c, "AI 值守当前处于全部暂停状态，不会自动回复任何渠道消息").FontSize(12.5).FontWeight(500).TextColor(p.Warn)
				})
				if components.PrimaryButton(c, "ov_resume_global", "恢复正常工作").Disabled(s.Busy).Clicked() {
					s.ToggleGlobalPause(c, false)
				}
			})
		}

		// 1. 4 Spacious Executive KPI Cards in an equal-track Grid
		wxReplies, biliReplies, v2exReplies := 0, 0, 0
		for _, ps := range mo.Platforms {
			switch strings.ToLower(ps.Platform) {
			case "wechat":
				wxReplies = ps.Replied
			case "bilibili":
				biliReplies = ps.Replied
			case "v2ex":
				v2exReplies = ps.Replied
			}
		}
		replyBreakdown := fmt.Sprintf("微信群 %d · B站 %d · V2EX %d", wxReplies, biliReplies, v2exReplies)

		convRate := "—"
		if mo.KPI.FetchedCount > 0 {
			pct := float64(mo.KPI.UsefulCount) * 100 / float64(mo.KPI.FetchedCount)
			convRate = fmt.Sprintf("转化率 %.0f%%", pct)
		}

		statusVal := "运行平稳"
		statusCap := fmt.Sprintf("%d 个监控目标值守中", mo.KPI.ActiveTargets)
		statusTone := components.ToneOK
		if mo.KPI.AlertCount > 0 {
			statusVal = fmt.Sprintf("%d 项待关注", mo.KPI.AlertCount)
			statusCap = "请查看右侧待关注事项"
			statusTone = components.ToneDanger
		} else if s.IsGlobalPaused() {
			statusVal = "已暂停工作"
			statusCap = "总闸已开启，随时可恢复"
			statusTone = components.ToneWarn
		}

		ui.Grid(c).FillWidth().ColumnTracks(ui.Fr(1), ui.Fr(1), ui.Fr(1), ui.Fr(1)).Gap(16).Children(func() {
			components.MetricCard(c, p, "AI 已发出回复", fmt.Sprintf("%d", mo.KPI.SentCount), replyBreakdown, components.ToneOK, false)
			components.MetricCard(c, p, "抓取评论与消息", fmt.Sprintf("%d", mo.KPI.FetchedCount), s.TimeRangeLabel()+"渠道覆盖", components.ToneInfo, false)
			components.MetricCard(c, p, "筛出有效线索", fmt.Sprintf("%d", mo.KPI.UsefulCount), convRate, components.ToneInfo, false)
			components.MetricCard(c, p, "当前运行状态", statusVal, statusCap, statusTone, true)
		})

		// 2. Main 2:1 Split
		ui.Row(c).FillWidth().Gap(20).AlignItems(ui.Start).Children(func() {
			// Left 2/3: AI 刚刚做了什么 (最新回复 | 精选线索)
			ui.Column(c).Grow(2).Gap(12).Children(func() {
				components.CardWithHeader(c, p, "AI 刚刚做了什么", s.TimeRangeLabel()+"各渠道互动精选", func() {
					components.SegmentedControl(c, p, "ov_activity_tab", &s.OverviewTab, false, "最新回复", "精选线索")
				}, func() {
					items := mo.RecentItems
					emptyMsg := "当前时间范围内暂无最新回复记录"
					if s.OverviewTab == 1 {
						items = mo.Highlights
						emptyMsg = "当前时间范围内暂无精选线索"
					}
					if len(items) == 0 {
						components.EmptyState(c, p, "tray", icons.Tray, emptyMsg, "切换时间范围或点击刷新查看最新互动", "刷新数据", func() {
							s.TriggerRefresh(c)
						})
						return
					}
					ui.Column(c).FillWidth().Gap(12).Children(func() {
						for i, it := range items {
							s.renderOverviewActivityCard(c, p, i, it)
						}
					})
					ui.Row(c).FillWidth().Justify(ui.End).Padding(6, 0, 0, 0).Children(func() {
						if components.GhostButton(c, p, "ov_view_all_feed", "查看全部互动明细").Clicked() {
							s.ActiveView = ViewFeed
							if s.OverviewTab == 1 {
								s.FeedTab = 1
							} else {
								s.FeedTab = 0
							}
							s.ReloadFeed(c)
						}
					})
				})
			})

			// Right 1/3: 各渠道状态简报 + 需要关注
			ui.Column(c).Grow(1).Gap(16).Children(func() {
				components.CardWithHeader(c, p, "各渠道状态简报", "点击进入对应渠道管理", nil, func() {
					if len(mo.Platforms) == 0 {
						ui.Text(c, "暂无已接入渠道").FontSize(12.5).TextColor(p.TextMuted)
						return
					}
					components.DataList(c, p, func() {
						for i, ps := range mo.Platforms {
							s.renderPlatformSummaryRow(c, p, i, ps)
						}
					})
				})

				components.CardWithHeader(c, p, "需要关注", "", func() {
					if len(mo.Alerts) > 0 {
						components.StatusPill(c, p, fmt.Sprintf("%d 项", len(mo.Alerts)), components.ToneDanger)
					}
				}, func() {
					if len(mo.Alerts) == 0 {
						components.AlertBanner(c, p, components.ToneOK, "运行状态良好", "暂无异常，各渠道运行平稳")
						return
					}
					components.DataList(c, p, func() {
						for i, al := range mo.Alerts {
							s.renderOverviewAlertRow(c, p, i, al)
						}
					})
				})
			})
		})
	})
}

func (s *Store) renderOverviewActivityCard(c *ui.Context, p theme.Palette, idx int, it client.MonitorItem) {
	sender, content := primaryUserSummary(it)
	statusText, statusTone := monitorItemStatusLabel(it)

	linkClicked := false
	card := components.SubtlePanel(p, ui.Column(c).Key(fmt.Sprintf("ov_act_%d_%s", idx, it.ID)).FillWidth().
		Padding(14, 16).Gap(10).
		Cursor(ui.CursorPointer))
	if card.Pressed() {
		card.Background(p.SurfacePressed).Border(1, p.BorderStrong)
	} else if card.Hovered() {
		card.Background(p.SurfaceHover).Border(1, p.BorderStrong)
	}
	card.Children(func() {
		// Header row: Platform tag + Container Name + External Link + Time
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Grow(1).Gap(8).AlignItems(ui.Center).Children(func() {
				components.TagPill(c, p, components.PlatformLabel(it.Platform), monitorPlatformTone(it.Platform))
				ui.Text(c, nonEmptyOr(it.ContainerName, s.ContainerDisplayName(it.SourceContainerID, ""))).
					FontSize(13).FontWeight(600).TextColor(p.Text).SingleLine()
				if it.Category == "dry_run" || it.Delivery == "unknown" || it.Category == "failed" {
					components.StatusPill(c, p, statusText, statusTone)
				}
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if it.SourceURL != "" {
					extLabel := "打开原帖"
					if strings.ToLower(it.Platform) == "bilibili" {
						extLabel = "打开原视频"
					}
					if s.renderExternalLinkBtn(c, p, fmt.Sprintf("ov_ext_%d_%s", idx, it.ID), extLabel, it.SourceURL) {
						linkClicked = true
					}
				}
				ui.Text(c, components.FormatLocalClock(&it.OccurredAt)).FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted).SingleLine()
			})
		})

		// Original user comment summary
		if strings.TrimSpace(content) != "" {
			prefix := "用户消息："
			if sender != "" {
				prefix = sender + "："
			}
			ui.Text(c, prefix+content).FontSize(12.5).TextColor(p.TextSecondary)
		}

		// Highlighted AI reply block
		if strings.TrimSpace(it.ReplyText) != "" {
			accentColor := p.Accent
			if it.Category == "dry_run" {
				accentColor = p.Warn
			}
			ui.Row(c).FillWidth().Gap(10).Padding(8, 12).Radius(8).Background(p.CardBg).Border(1, p.Line).AlignItems(ui.Stretch).Children(func() {
				ui.Box(c).Width(3).Radius(2).Background(accentColor)
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					replyTag := "AI 回复"
					if it.Category == "dry_run" {
						replyTag = "AI 试运行拟回复（未发出）"
					} else if it.Category == "forwarded" {
						replyTag = "跨平台转告内容"
					}
					ui.Text(c, replyTag).FontSize(11).FontWeight(600).TextColor(accentColor)
					ui.Text(c, it.ReplyText).FontSize(12.5).TextColor(p.Text)
				})
			})
		}
	})
	if components.ButtonPolish(card).Clicked() && !linkClicked {
		s.OpenFeedItemDrawer(c, it)
	}
}

func (s *Store) renderPlatformSummaryRow(c *ui.Context, p theme.Palette, idx int, ps client.PlatformSummary) {
	modeLabel := "正式运行"
	modeTone := components.ToneOK
	if ps.DryRun != nil && *ps.DryRun {
		modeLabel = "试运行"
		modeTone = components.ToneWarn
	}
	if !ps.Online {
		modeLabel = "离线"
		modeTone = components.ToneDanger
	}

	row := ui.Row(c).Key(fmt.Sprintf("ov_plat_%d_%s", idx, ps.Platform)).FillWidth().
		PaddingY(12).PaddingX(6).Radius(8).
		Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).
		Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(ps.Label)
	if row.Pressed() {
		row.Background(p.SurfacePressed)
	} else if row.Hovered() {
		row.Background(p.SurfaceHover)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, nonEmptyOr(ps.Label, components.HumanPlatformLabel(ps.Platform))).FontSize(13.5).FontWeight(600).TextColor(p.Text).SingleLine()
				components.StatusPill(c, p, modeLabel, modeTone)
			})
			ui.Text(c, fmt.Sprintf("%s回复 %d · 抓评 %d · 监控中 %d/%d",
				s.TimeRangeLabel(), ps.Replied, ps.Fetched, ps.ActiveTargetCount, ps.TargetCount)).
				FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted).SingleLine()
		})
		components.SFIcon(c, "chevron.right", components.Icons().ChevronRight, 14, p.TextMuted)
	})
	if components.ButtonPolish(row).Clicked() {
		s.JumpToTargetsForPlatform(ps.Platform)
	}
}

func (s *Store) renderOverviewAlertRow(c *ui.Context, p theme.Palette, idx int, al client.MonitorAlert) {
	tone := components.ToneWarn
	if strings.EqualFold(al.Severity, "danger") || strings.EqualFold(al.Severity, "error") || al.Code == "delivery_unknown" {
		tone = components.ToneDanger
	}
	row := ui.Row(c).Key(fmt.Sprintf("ov_alert_%d_%s", idx, al.ID)).FillWidth().
		PaddingY(10).PaddingX(6).Radius(8).
		Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).
		Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(nonEmptyOr(al.Title, al.Summary))
	if row.Pressed() {
		row.Background(p.SurfacePressed)
	} else if row.Hovered() {
		row.Background(p.SurfaceHover)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Gap(3).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				components.StatusPill(c, p, nonEmptyOr(al.Title, components.AttentionCodeLabel(al.Code)), tone)
				if al.ContainerName != "" {
					ui.Text(c, al.ContainerName).FontSize(11.5).FontWeight(500).TextColor(p.TextSecondary).SingleLine()
				}
			})
			if al.Summary != "" {
				ui.Text(c, al.Summary).FontSize(12).FontFeatures("tnum").TextColor(p.TextMuted)
			}
		})
		components.SFIcon(c, "chevron.right", components.Icons().ChevronRight, 14, p.TextMuted)
	})
	if components.ButtonPolish(row).Clicked() {
		s.JumpToAlert(c, al)
	}
}
