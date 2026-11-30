package app

import (
	"fmt"
	"strings"

	"jinx-desktop/client"
	"jinx-desktop/components"
	"jinx-desktop/theme"

	"github.com/egoist/mygo/ui"
)

func (s *Store) renderTargetsView(c *ui.Context, p theme.Palette) {
	mt := s.MonitorTargets
	if mt == nil {
		components.Card(c, p, "监控管理", func() {
			ui.Text(c, "正在加载监控目标…").FontSize(13).TextColor(p.TextMuted)
		})
		return
	}

	ui.Column(c).FillWidth().Gap(18).Children(func() {
		// Channel Tabs
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
			components.SegmentedControl(c, p, "targets_channel_tab", &s.TargetsTab, false,
				"微信群", "B站视频", "V2EX 帖子", "转告与代发")
			ui.Text(c, fmt.Sprintf("共 %d 个监控目标", len(mt.Targets))).
				FontSize(12).FontFeatures("tnum").TextColor(p.TextMuted).SingleLine()
		})

		switch s.TargetsTab {
		case 0:
			s.renderWechatTargetsTab(c, p, mt)
		case 1:
			s.renderBilibiliTargetsTab(c, p, mt)
		case 2:
			s.renderV2EXTargetsTab(c, p, mt)
		case 3:
			s.renderForwardAndDirectTab(c, p, mt)
		}
	})
}

func (s *Store) targetsForPlatform(mt *client.MonitorTargetsView, platform string) []client.MonitorTarget {
	out := make([]client.MonitorTarget, 0)
	for _, t := range mt.Targets {
		if strings.EqualFold(t.Platform, platform) {
			out = append(out, t)
		}
	}
	return out
}

func (s *Store) renderWechatTargetsTab(c *ui.Context, p theme.Palette, mt *client.MonitorTargetsView) {
	ui.Column(c).FillWidth().Gap(16).Children(func() {
		// Inline Quick-Add: 新增群配置
		components.CardWithHeader(c, p, "新增群配置", "输入群名称与群标识，即可纳入 AI 值守", nil, func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c.Key("add_wx_id"), &s.AddWechatID).Placeholder("群标识（例如 200001@chatroom）").Grow(1)
				ui.TextInput(c.Key("add_wx_name"), &s.AddWechatName).Placeholder("群显示名称（选填）").Width(220)
				if ui.PrimaryButton(c.Key("add_wx_btn"), "新增群配置").Disabled(s.Busy).Clicked() {
					s.AddMonitorTarget(c, "wechat", s.AddWechatID, s.AddWechatName)
					s.AddWechatID = ""
					s.AddWechatName = ""
				}
			})
		})

		targets := s.targetsForPlatform(mt, "wechat")
		if len(targets) == 0 {
			components.Card(c, p, "", func() {
				ui.Text(c, "暂未配置微信群监控目标").FontSize(13).TextColor(p.TextMuted)
			})
			return
		}
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			for i, t := range targets {
				s.renderTargetCard(c, p, i, t)
			}
		})
	})
}

func (s *Store) renderBilibiliTargetsTab(c *ui.Context, p theme.Palette, mt *client.MonitorTargetsView) {
	ui.Column(c).FillWidth().Gap(16).Children(func() {
		// Quick-add inline bar
		components.CardWithHeader(c, p, "添加 B站视频监控", "粘贴视频链接或 BV 号，立即开始抓取评论区线索", nil, func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c.Key("add_bili_input"), &s.AddBiliInput).Placeholder("粘贴 B站视频链接或 BV 号（例如 BV1example0009）").Grow(1)
				ui.TextInput(c.Key("add_bili_title"), &s.AddBiliTitle).Placeholder("视频备注名（选填）").Width(220)
				if ui.PrimaryButton(c.Key("add_bili_btn"), "添加视频监控").Disabled(s.Busy).Clicked() {
					s.AddMonitorTarget(c, "bilibili", s.AddBiliInput, s.AddBiliTitle)
					s.AddBiliInput = ""
					s.AddBiliTitle = ""
				}
			})
		})

		targets := s.targetsForPlatform(mt, "bilibili")
		if len(targets) == 0 {
			components.Card(c, p, "", func() {
				ui.Text(c, "暂未添加 B站视频监控").FontSize(13).TextColor(p.TextMuted)
			})
		} else {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				for i, t := range targets {
					s.renderTargetCard(c, p, i, t)
				}
			})
		}

		// 关键词自动发现视频
		if len(mt.SearchTargets) > 0 {
			components.CardWithHeader(c, p, "关键词自动发现视频", "开启后将按关键词定期发现新视频并纳入评论区监控", nil, func() {
				components.DataList(c, p, func() {
					for i, st := range mt.SearchTargets {
						kw := st.Keyword
						enabled := st.Enabled
						ui.Row(c).Key(fmt.Sprintf("bili_kw_%d_%s", i, kw)).FillWidth().PaddingY(10).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
							ui.Column(c).Grow(1).Gap(2).Children(func() {
								ui.Text(c, kw).FontSize(13).FontWeight(600).TextColor(p.Text)
								meta := fmt.Sprintf("每次最多发现 %d 条视频", st.MaxVideos)
								if st.Order == "pubdate" {
									meta = "按最新发布 · " + meta
								} else if st.Order == "click" {
									meta = "按播放热度 · " + meta
								}
								ui.Text(c, meta).FontSize(11.5).TextColor(p.TextMuted)
							})
							sw := ui.Switch(c.Key(fmt.Sprintf("kw_sw_%d", i)), &enabled).Label("关键词开关 " + kw).Disabled(s.Busy)
							if sw.Changed() {
								s.ToggleSearchKeyword(c, kw, enabled)
							}
						})
					}
				})
			})
		}
	})
}

func (s *Store) renderV2EXTargetsTab(c *ui.Context, p theme.Palette, mt *client.MonitorTargetsView) {
	ui.Column(c).FillWidth().Gap(16).Children(func() {
		// Quick-add inline bar
		components.CardWithHeader(c, p, "添加 V2EX 帖子监控", "粘贴帖子链接或主题 ID，持续追踪社区讨论与线索", nil, func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c.Key("add_v2ex_input"), &s.AddV2EXInput).Placeholder("粘贴 V2EX 帖子链接或主题 ID（例如 100009）").Grow(1)
				ui.TextInput(c.Key("add_v2ex_title"), &s.AddV2EXTitle).Placeholder("帖子标题备注（选填）").Width(220)
				if ui.PrimaryButton(c.Key("add_v2ex_btn"), "添加帖子监控").Disabled(s.Busy).Clicked() {
					s.AddMonitorTarget(c, "v2ex", s.AddV2EXInput, s.AddV2EXTitle)
					s.AddV2EXInput = ""
					s.AddV2EXTitle = ""
				}
			})
		})

		targets := s.targetsForPlatform(mt, "v2ex")
		if len(targets) == 0 {
			components.Card(c, p, "", func() {
				ui.Text(c, "暂未添加 V2EX 帖子监控").FontSize(13).TextColor(p.TextMuted)
			})
			return
		}
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			for i, t := range targets {
				s.renderTargetCard(c, p, i, t)
			}
		})
	})
}

func (s *Store) renderTargetCard(c *ui.Context, p theme.Palette, idx int, t client.MonitorTarget) {
	isWechat := strings.EqualFold(t.Platform, "wechat")
	selected := s.TargetDrawerOpen && s.EditingTargetID == t.ContainerID

	card := ui.Column(c).Key(fmt.Sprintf("target_card_%d_%s", idx, t.ContainerID)).FillWidth().
		Padding(16, 18).Gap(12).Radius(12).
		Background(p.CardBg).Border(1, p.Border)
	if !p.Dark {
		card = card.Shadow(0, 1, 2, 0, ui.RGBA(15, 23, 42, 0.03))
	}
	if selected {
		card.Border(1.5, p.Accent)
	}

	card.Children(func() {
		// Top row: Name + External Link + Settings button
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
			titleBtn := ui.Row(c).Key(fmt.Sprintf("target_open_%d", idx)).Grow(1).Gap(8).AlignItems(ui.Center).
				Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(t.Name)
			titleBtn.Children(func() {
				ui.Text(c, t.Name).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine()
				if t.DryRun {
					components.StatusPill(c, p, "试运行", components.ToneWarn)
				} else {
					components.StatusPill(c, p, "正式运行", components.ToneOK)
				}
				if t.Paused {
					components.StatusPill(c, p, "已暂停", components.ToneNeutral)
				}
			})
			if titleBtn.Clicked() {
				s.OpenTargetDrawer(t)
			}

			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if t.URL != "" {
					s.renderExternalLinkBtn(c, p, fmt.Sprintf("target_ext_%d", idx), "打开原页面", t.URL)
				}
				if ui.Button(c.Key(fmt.Sprintf("target_cfg_%d", idx)), "规则设置").Label("规则设置 " + t.Name).Clicked() {
					s.OpenTargetDrawer(t)
				}
			})
		})

		// Funnel Stats row
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
			todayStats := fmt.Sprintf("今日抓评 %d · 有效 %d · 已回 %d",
				t.StatsToday.Fetched, t.StatsToday.Useful, t.StatsToday.Replied)
			totalStats := fmt.Sprintf("累计抓评 %d · 有效 %d · 已回 %d",
				t.StatsTotal.Fetched, t.StatsTotal.Useful, t.StatsTotal.Replied)
			ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
				ui.Text(c, todayStats).FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(p.TextSecondary).SingleLine()
				ui.Text(c, totalStats).FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted).SingleLine()
			})
		})

		ui.Divider(c)

		// Instant One-Click Switches Row
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Row(c).Gap(18).AlignItems(ui.Center).Children(func() {
				if !isWechat {
					scrape := t.ScrapingEnabled
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "抓取评论").FontSize(12).TextColor(p.TextSecondary)
						if ui.Switch(c.Key(fmt.Sprintf("sw_scrape_%s", t.ContainerID)), &scrape).
							Label("抓取评论 " + t.Name).Disabled(s.Busy || !t.CanToggleScrape).Changed() {
							s.ToggleTargetScrape(c, t, scrape)
						}
					})
				}

				reply := t.AutoReplyEnabled
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "自动回复").FontSize(12).TextColor(p.TextSecondary)
					if ui.Switch(c.Key(fmt.Sprintf("sw_reply_%s", t.ContainerID)), &reply).
						Label("自动回复 " + t.Name).Disabled(s.Busy || !t.CanToggleReply).Changed() {
						s.ToggleTargetReply(c, t, reply)
					}
				})

				if isWechat {
					paused := t.Paused
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "暂停接收").FontSize(12).TextColor(p.TextSecondary)
						if ui.Switch(c.Key(fmt.Sprintf("sw_pause_%s", t.ContainerID)), &paused).
							Label("暂停接收 " + t.Name).Disabled(s.Busy).Changed() {
							s.ToggleTargetPause(c, t, paused)
						}
					})
				}
			})

			// 试运行 / 正式 mode toggle button
			if t.DryRun {
				if ui.PrimaryButton(c.Key(fmt.Sprintf("btn_live_%s", t.ContainerID)), "切为正式发信").
					Label("切为正式发信 " + t.Name).Disabled(s.Busy).Clicked() {
					s.RequestTargetDryRunSwitch(c, t, false)
				}
			} else {
				if ui.Button(c.Key(fmt.Sprintf("btn_dry_%s", t.ContainerID)), "切回试运行").
					Label("切回试运行 " + t.Name).Disabled(s.Busy).Clicked() {
					s.RequestTargetDryRunSwitch(c, t, true)
				}
			}
		})
	})
}

func (s *Store) renderTargetSettingsDrawer(c *ui.Context, p theme.Palette) {
	target, ok := s.findMonitorTarget(s.EditingTargetID)
	if !ok {
		s.TargetDrawerOpen = false
		return
	}

	subtitle := components.HumanPlatformLabel(target.Platform)
	components.Drawer(c, p, "target_drawer", &s.TargetDrawerOpen, 520, "目标规则设置", subtitle, func() {
		if target.URL != "" {
			s.renderExternalLinkBtn(c, p, "target_drawer_ext", "打开原页面", target.URL)
		}
	}, func() {
		d := &s.TargetDraft
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			// Basic Identity
			s.labeledInput(c, p, "显示名称", "td_label", &d.TargetLabel, "给这个群/视频/帖子起一个好认的名字")

			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(8, 12).Radius(8).Background(p.SubtleBg).Border(1, p.Border).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Text(c, "仅被 @ 时回复").FontSize(12.5).FontWeight(500).TextColor(p.Text)
					ui.Text(c, "开启后仅当有人主动 @ 助手时才介入回复").FontSize(11).TextColor(p.TextMuted)
				})
				ui.Switch(c.Key("td_mention_only"), &d.MentionOnly).Label("仅被 @ 时回复")
			})

			// Scenario Template
			ui.Column(c).FillWidth().Gap(5).Children(func() {
				ui.Text(c, "场景模板").FontSize(12).FontWeight(500).TextColor(p.Text)
				ui.Select(c.Key("td_scenario"), &d.Scenario, s.ScenarioOptions(d.Scenario)).FillWidth()
			})

			// Tone & Goal
			s.labeledInput(c, p, "回复语气", "td_tone", &d.Tone, "例如：专业简洁、友好回应")
			s.labeledInput(c, p, "回复目标", "td_goal", &d.ResponseGoal, "例如：解答产品使用疑问并收集高价值反馈")

			// Keywords
			s.labeledInput(c, p, "业务触发关键词", "td_promo_kw", &d.PromoKeywordsText, "多个关键词用逗号分隔，例如：试用，下载，定价")
			s.labeledInput(c, p, "屏蔽词", "td_block_kw", &d.KeywordBlocklistText, "命中这些词时自动跳过，逗号分隔")

			// Numeric Limits
			ui.Row(c).FillWidth().Gap(10).Children(func() {
				ui.Column(c).Grow(1).Gap(5).Children(func() {
					ui.Text(c, "最大回复字数").FontSize(12).FontWeight(500).TextColor(p.Text)
					ui.TextInput(c.Key("td_max_runes"), &d.MaxReplyRunes).Placeholder("400").FillWidth()
				})
				ui.Column(c).Grow(1).Gap(5).Children(func() {
					ui.Text(c, "每日推广上限").FontSize(12).FontWeight(500).TextColor(p.Text)
					ui.TextInput(c.Key("td_promo_cap"), &d.PromoDailyCap).Placeholder("2").FillWidth()
				})
			})

			ui.Row(c).FillWidth().Gap(10).Children(func() {
				ui.Column(c).Grow(1).Gap(5).Children(func() {
					ui.Text(c, "发言频率上限（窗口秒数）").FontSize(12).FontWeight(500).TextColor(p.Text)
					ui.TextInput(c.Key("td_win_sec"), &d.ReplyWindowSec).Placeholder("60").FillWidth()
				})
				ui.Column(c).Grow(1).Gap(5).Children(func() {
					ui.Text(c, "发言频率上限（最大条数）").FontSize(12).FontWeight(500).TextColor(p.Text)
					ui.TextInput(c.Key("td_win_max"), &d.MaxRepliesInWindow).Placeholder("2").FillWidth()
				})
			})

			ui.Divider(c)

			// Footer Actions: Save (1-click) & Remove
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
				if target.CanDelete {
					if ui.Button(c.Key("td_remove_btn"), "移除监控").Disabled(s.Busy).Clicked() {
						s.RemoveMonitorTarget(c, target.ContainerID, target.Platform)
					}
				} else {
					ui.Box(c).Width(1)
				}
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c.Key("td_cancel_btn"), "取消").Clicked() {
						s.TargetDrawerOpen = false
					}
					if ui.PrimaryButton(c.Key("td_save_btn"), "保存设置").Disabled(s.Busy).Clicked() {
						s.SaveTargetRuleDraft(c)
					}
				})
			})
		})
	})
}

func (s *Store) labeledInput(c *ui.Context, p theme.Palette, label, key string, val *string, placeholder string) {
	ui.Column(c).FillWidth().Gap(5).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.Text)
		ui.TextInput(c.Key(key), val).Placeholder(placeholder).FillWidth()
	})
}

func (s *Store) renderForwardAndDirectTab(c *ui.Context, p theme.Palette, mt *client.MonitorTargetsView) {
	targetOpts, _ := s.TargetSelectOptions()
	if s.NewFwdTargetLabel == "" && len(targetOpts) > 0 {
		s.NewFwdTargetLabel = targetOpts[0]
	}
	if s.DirectTargetLabel == "" && len(targetOpts) > 0 {
		s.DirectTargetLabel = targetOpts[0]
	}

	ui.Column(c).FillWidth().Gap(18).Children(func() {
		// 1. Cross-platform Forwarding Rules
		components.CardWithHeader(c, p, "跨平台线索转告规则", "将 B站或 V2EX 发现的高价值评论自动转告到指定微信群", nil, func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				components.AlertBanner(c, p, components.ToneInfo, "无需转告也能看线索",
					"也可不配置微信转告，直接在「互动明细 → 精选线索」中查看发现的有价值评论。")

				if len(mt.ForwardRules) == 0 {
					ui.Text(c, "暂未配置转告规则").FontSize(12.5).TextColor(p.TextMuted)
				} else {
					components.DataList(c, p, func() {
						for i, fr := range mt.ForwardRules {
							ui.Row(c).Key(fmt.Sprintf("fwd_row_%d", i)).FillWidth().PaddingY(10).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
								ui.Column(c).Grow(1).Gap(3).Children(func() {
									srcName := s.ContainerDisplayName(fr.SourceContainerID, "")
									dstName := s.ContainerDisplayName(fr.TargetContainerID, "")
									ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
										ui.Text(c, fmt.Sprintf("%s → %s", srcName, dstName)).FontSize(13).FontWeight(600).TextColor(p.Text)
										if fr.DryRun {
											components.StatusPill(c, p, "试运行", components.ToneWarn)
										} else {
											components.StatusPill(c, p, "正式转告", components.ToneOK)
										}
									})
									if fr.Template != "" {
										ui.Text(c, "模板："+fr.Template).FontSize(11.5).TextColor(p.TextMuted)
									}
								})
								if ui.Button(c.Key(fmt.Sprintf("fwd_del_%d", i)), "删除").Disabled(s.Busy).Clicked() {
									s.DeleteForwardRule(c, i)
								}
							})
						}
					})
				}

				ui.Divider(c)
				ui.Text(c, "新增转告规则").FontSize(12.5).FontWeight(600).TextColor(p.Text)
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c.Key("fwd_src_input"), &s.NewFwdSource).Placeholder("来源标识（例如 bilibili:BV1example0001）").Grow(1)
					ui.Select(c.Key("fwd_dst_sel"), &s.NewFwdTargetLabel, targetOpts).Width(210)
				})
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c.Key("fwd_tpl_input"), &s.NewFwdTemplate).Placeholder("转告文案模板（选填）").Grow(1)
					ui.Checkbox(c.Key("fwd_dry_cb"), &s.NewFwdDryRun, "先试运行")
					if ui.PrimaryButton(c.Key("fwd_add_btn"), "添加转告规则").Disabled(s.Busy).Clicked() {
						s.AddForwardRule(c)
					}
				})
			})
		})

		// 2. Manual Direct Send Card
		components.CardWithHeader(c, p, "手动发送一条消息", "跳过 AI 推理，直接向指定群或评论区发送一条通知消息", nil, func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "发送目标").FontSize(12).TextColor(p.TextSecondary)
					ui.Select(c.Key("direct_target_sel"), &s.DirectTargetLabel, targetOpts).Width(240)
					ui.Checkbox(c.Key("direct_dry_cb"), &s.DirectDryRun, "试运行（不向真实用户发出）")
				})
				ui.TextInput(c.Key("direct_text_input"), &s.DirectText).Placeholder("输入要发送的消息内容…").FillWidth()
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.PrimaryButton(c.Key("direct_send_btn"), "立即发送").Disabled(s.Busy).Clicked() {
						s.SendDirectMessage(c)
					}
				})
				if s.LastDirectResult != nil {
					resMsg := "已提交发送"
					if s.LastDirectResult.DryRun {
						resMsg = "试运行完成（未向真实用户发出）"
					}
					components.AlertBanner(c, p, components.ToneOK, "最近一次代发结果", resMsg)
				}
			})
		})
	})
}
