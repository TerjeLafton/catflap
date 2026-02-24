package controller

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

type GatewayReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

func (r *GatewayReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&gatewayv1.Gateway{}).
		Complete(r)
}

func (r *GatewayReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := log.FromContext(ctx).WithValues("controller", "Gateway")

	var gateway gatewayv1.Gateway
	if err := r.Get(ctx, req.NamespacedName, &gateway); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	var gatewayClass gatewayv1.GatewayClass
	gatewayClassKey := client.ObjectKey{Name: string(gateway.Spec.GatewayClassName)}
	if err := r.Get(ctx, gatewayClassKey, &gatewayClass); err != nil {
		if apierrors.IsNotFound(err) {
			log.Error(err, "requested GatewayClass could not be found", "name", string(gateway.Spec.GatewayClassName))

			meta.SetStatusCondition(&gateway.Status.Conditions, metav1.Condition{
				Type:               string(gatewayv1.GatewayConditionAccepted),
				Status:             metav1.ConditionFalse,
				Reason:             string(gatewayv1.GatewayReasonInvalidParameters),
				Message:            "GatewayClass not found",
				ObservedGeneration: gateway.Generation,
			})
			if updateErr := r.Status().Update(ctx, &gateway); updateErr != nil {
				log.Error(updateErr, "failed to update status")
			}

			return ctrl.Result{}, err
		}

		log.Error(err, "failed to fetch GatewayClass", "name", string(gateway.Spec.GatewayClassName))
		return ctrl.Result{}, err
	}

	if gatewayClass.Spec.ControllerName != controllerName {
		return ctrl.Result{}, nil
	}

	labels := map[string]string{"catflap.io/gateway": gateway.Name}

	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("catflap-proxy-%s", gateway.Name),
			Namespace: gateway.Namespace,
		},
	}
	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, configMap, func() error {
		if configMap.Data == nil {
			configMap.Data = map[string]string{"config.json": "{}"}
		}
		return ctrl.SetControllerReference(&gateway, configMap, r.Scheme)
	})
	if err != nil {
		return ctrl.Result{}, r.setNotProgrammed(ctx, &gateway, err, "Failed to reconcile proxy config")
	}
	log.Info("reconciled proxy config", "operation", op)

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("catflap-proxy-%s", gateway.Name),
			Namespace: gateway.Namespace,
		},
	}
	op, err = controllerutil.CreateOrUpdate(ctx, r.Client, deployment, func() error {
		deployment.Spec.Replicas = ptr.To(int32(1))
		deployment.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
		deployment.Spec.Template = corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels: labels,
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name:            "proxy",
					Image:           "catflap-proxy:latest",
					ImagePullPolicy: corev1.PullNever,
					Ports: []corev1.ContainerPort{{
						ContainerPort: 8080,
					}},
					VolumeMounts: []corev1.VolumeMount{{
						Name:      "config",
						MountPath: "/etc/catflap",
						ReadOnly:  true,
					}},
				}},
				Volumes: []corev1.Volume{{
					Name: "config",
					VolumeSource: corev1.VolumeSource{
						ConfigMap: &corev1.ConfigMapVolumeSource{
							LocalObjectReference: corev1.LocalObjectReference{
								Name: fmt.Sprintf("catflap-proxy-%s", gateway.Name),
							},
						},
					},
				}},
			},
		}
		return ctrl.SetControllerReference(&gateway, deployment, r.Scheme)
	})
	if err != nil {
		return ctrl.Result{}, r.setNotProgrammed(ctx, &gateway, err, "Failed to reconcile proxy deployment")
	}
	log.Info("reconciled proxy deployment", "operation", op)

	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("catflap-proxy-%s", gateway.Name),
			Namespace: gateway.Namespace,
		},
	}
	op, err = controllerutil.CreateOrUpdate(ctx, r.Client, service, func() error {
		service.Spec.Type = corev1.ServiceTypeLoadBalancer
		service.Spec.Selector = labels
		service.Spec.Ports = nil
		for _, l := range gateway.Spec.Listeners {
			service.Spec.Ports = append(service.Spec.Ports, corev1.ServicePort{
				Name:       string(l.Name),
				Port:       int32(l.Port),
				TargetPort: intstr.FromInt(8080),
				Protocol:   corev1.ProtocolTCP,
			})
		}
		return ctrl.SetControllerReference(&gateway, service, r.Scheme)
	})
	if err != nil {
		return ctrl.Result{}, r.setNotProgrammed(ctx, &gateway, err, "Failed to reconcile proxy service")
	}
	log.Info("reconciled proxy service", "operation", op)

	gateway.Status.Addresses = nil
	for _, ingress := range service.Status.LoadBalancer.Ingress {
		gateway.Status.Addresses = append(gateway.Status.Addresses, gatewayv1.GatewayStatusAddress{
			Value: ingress.IP,
		})
	}

	r.setProgrammed(ctx, &gateway)

	return ctrl.Result{}, nil
}

func (r *GatewayReconciler) setProgrammed(ctx context.Context, gw *gatewayv1.Gateway) {
	meta.SetStatusCondition(&gw.Status.Conditions, metav1.Condition{
		Type:               string(gatewayv1.GatewayConditionAccepted),
		Status:             metav1.ConditionTrue,
		Reason:             string(gatewayv1.GatewayReasonAccepted),
		Message:            "Gateway accepted",
		ObservedGeneration: gw.Generation,
	})
	meta.SetStatusCondition(&gw.Status.Conditions, metav1.Condition{
		Type:               string(gatewayv1.GatewayConditionProgrammed),
		Status:             metav1.ConditionTrue,
		Reason:             string(gatewayv1.GatewayReasonProgrammed),
		Message:            "Proxy deployment is ready",
		ObservedGeneration: gw.Generation,
	})

	gw.Status.Listeners = nil
	for _, l := range gw.Spec.Listeners {
		gw.Status.Listeners = append(gw.Status.Listeners, gatewayv1.ListenerStatus{
			Name: l.Name,
			SupportedKinds: []gatewayv1.RouteGroupKind{{
				Group: groupPtr(gatewayv1.GroupName),
				Kind:  "HTTPRoute",
			}},
			Conditions: []metav1.Condition{
				{
					Type:               string(gatewayv1.ListenerConditionAccepted),
					Status:             metav1.ConditionTrue,
					Reason:             string(gatewayv1.ListenerReasonAccepted),
					Message:            "Listener accepted",
					ObservedGeneration: gw.Generation,
					LastTransitionTime: metav1.Now(),
				},
				{
					Type:               string(gatewayv1.ListenerConditionProgrammed),
					Status:             metav1.ConditionTrue,
					Reason:             string(gatewayv1.ListenerReasonProgrammed),
					Message:            "Listener programmed",
					ObservedGeneration: gw.Generation,
					LastTransitionTime: metav1.Now(),
				},
				{
					Type:               string(gatewayv1.ListenerConditionResolvedRefs),
					Status:             metav1.ConditionTrue,
					Reason:             string(gatewayv1.ListenerReasonResolvedRefs),
					Message:            "All references resolved",
					ObservedGeneration: gw.Generation,
					LastTransitionTime: metav1.Now(),
				},
			},
		})
	}

	if updateErr := r.Status().Update(ctx, gw); updateErr != nil {
		log.FromContext(ctx).Error(updateErr, "failed to update status")
	}
}

func (r *GatewayReconciler) setNotProgrammed(ctx context.Context, gw *gatewayv1.Gateway, err error, message string) error {
	log.FromContext(ctx).Error(err, message)
	meta.SetStatusCondition(&gw.Status.Conditions, metav1.Condition{
		Type:               string(gatewayv1.GatewayConditionAccepted),
		Status:             metav1.ConditionTrue,
		Reason:             string(gatewayv1.GatewayReasonAccepted),
		Message:            "Gateway accepted",
		ObservedGeneration: gw.Generation,
	})
	meta.SetStatusCondition(&gw.Status.Conditions, metav1.Condition{
		Type:               string(gatewayv1.GatewayConditionProgrammed),
		Status:             metav1.ConditionFalse,
		Reason:             string(gatewayv1.GatewayReasonInvalid),
		Message:            message,
		ObservedGeneration: gw.Generation,
	})
	if updateErr := r.Status().Update(ctx, gw); updateErr != nil {
		log.FromContext(ctx).Error(updateErr, "failed to update status")
	}
	return err
}

func groupPtr(name string) *gatewayv1.Group {
	group := gatewayv1.Group(name)
	return &group
}
