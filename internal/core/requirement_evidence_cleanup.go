package core

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"syscall"
)

// このファイルは、要求の証跡のファイルを消す共通の処理を持つ。区切りを分けない回答と、区切りを分ける保留を開いたままの
// 取り下げは discardRequirementEvidence を呼ぶ。要求の解決は、自分の書き込みのトランザクションの中で、同じ削除
// （removeRequirementEvidence）と作業ログの記録を呼ぶ。

var (
	errRequirementEvidenceOutside    = errors.New("the evidence resolves outside the requirement evidence directory")
	errRequirementEvidenceNotRegular = errors.New("the evidence is not a regular file")
)

// discardRequirementEvidence は証跡の場所 evidencePath のファイルを、removeRequirementEvidence の守りで消す。
// 消さなかった・消せなかったときは、作業ログに requirement_evidence_cleanup_failed を残す。作業ログの対象は entity と entityID。
// 呼ぶのは、呼び出し元の書き込みが成立した後。誤りは返さない（ctx の取り消しにも
// 従わない）。
func (s *Store) discardRequirementEvidence(ctx context.Context, evidencePath, entity string, entityID int64, actor string) {
	ctx = context.WithoutCancel(ctx)
	failed := s.removeRequirementEvidence(evidencePath)
	if failed == nil {
		return
	}
	// 作業ログも書けなければ、残す先が無い。
	_ = s.mutateAs(ctx, actor, ChannelCLI, VerificationNone, func(_ *sql.Tx, rec *activityRecorder) error {
		return recordRequirementEvidenceCleanupFailed(rec, entity, entityID, evidencePath, failed)
	})
}

// removeRequirementEvidence は証跡の場所 evidencePath のファイルを消す。消すのは、置き場の直下の evidencePath の名前
// （path.Base）そのもので、それがリンクでない通常のファイルのときだけ（リンクはたどらず消さない。書き込みの
// errRequirementEvidenceTargetLink と同じ守り）。ファイルがすでに無ければ、置き場を検査せず何もしない。
// ファイルがあれば、置き場の実体がワークスペースの実体の .flywheel/ の下にあることを確かめてから消す
// （外なら errRequirementEvidenceOutside、通常のファイルでなければ errRequirementEvidenceNotRegular を含む誤り）。
func (s *Store) removeRequirementEvidence(evidencePath string) error {
	clean := path.Clean(evidencePath)
	if path.Dir(clean) != requirementEvidenceDir {
		return errRequirementEvidenceOutside
	}
	name := path.Base(clean)
	if _, err := os.Lstat(filepath.Join(s.workspace, filepath.FromSlash(clean))); errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil
	}
	base, err := flywheelPlacement(s.workspace, requirementEvidenceDir, errRequirementEvidenceOutside)
	if err != nil {
		return err
	}
	target := filepath.Join(base, name)
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errRequirementEvidenceNotRegular
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func recordRequirementEvidenceCleanupFailed(rec *activityRecorder, entity string, entityID int64, evidencePath string, failed error) error {
	return rec.record(entity, entityID, ActivityActionRequirementEvidenceCleanupFailed, nil,
		map[string]any{"path": evidencePath, "reason": failed.Error()})
}
